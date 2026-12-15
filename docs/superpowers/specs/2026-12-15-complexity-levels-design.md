# Complexity as named levels (ADEVT-10)

Full design. Status: approved by the owner 2026-12-15, including the breaking API change under Constraints.

## Intent

An item's complexity is a subjective, proposed rating of how hard the item is. Today it is a positive integer (`work_items.complexity`, migration `000015_add_complexity`), checked against an optional per-project list (`projects.allowed_complexity_values`): story points, in effect. The owner wants to pick it from a dropdown of named levels instead of typing a number, and wants it to be a field of its own, separate from labels, like priority. It stays a field: it is not being removed ([ADEVT-1125](http://localhost:3000/personal/projects/ADEVT/items/1125), which planned to remove it, no longer fits).

It is not tied to agent effort, although the scale's names match loom's effort levels.

## Goals

- Complexity is one of four levels, `low`, `medium`, `high`, `xhigh`, or unset. The same scale in every project.
- It is picked from a dropdown wherever an item is created or edited.
- It shows, sorts and filters everywhere priority does in item lists, and shows on board, mobile and graph cards.
- Agents can read, set, clear and filter on it through MCP.
- It reaches transition-action placeholders and the assistant's context the way priority does.

## Non-goals

- Labels. Complexity is not stored as, or synced with, `complexity/*` labels.
- A per-project scale. The `allowed_complexity_values` setting is removed, not converted.
- Linking complexity to the effort of an agent session.
- A size attribute ([ADEVT-9](http://localhost:3000/personal/projects/ADEVT/items/9)). It may later copy this design; nothing here is built for it.
- A general "custom pick-one attributes" mechanism.
- Bulk-editing complexity from a list. Priority has no bulk edit either.
- Priority's SLA, queue, inbox, portal, escalation, notification and milestone-dashboard uses. Complexity drives none of them.

## Anti-goals

- Existing complexity numbers disappearing without trace. The owner re-sets them by hand, so each item must show what it had.
- A complexity badge that reads as a priority badge (same colours, same place, no label).
- Rating an item by default. An unset complexity means nobody has rated it; it must never show as `medium`.

## Constraints

- **Breaking API change.** `complexity` changes from a number to a string, and the project's `allowed_complexity_values` goes. The root `CLAUDE.md` says to ask before a breaking change and to deprecate instead. Deprecation can't apply: no number maps onto a level and the migration clears the numbers, so there is nothing for the old form to keep doing. **The owner's approval of this design is the approval of this change.** The web app and MCP change on the same branch. What breaks:
  - the owner's own scripts that send or read a number;
  - every already-installed MCP server built before this change: the loom host's `weaver-mcp`, the assistant container's image and Claude Desktop MCPB bundles. Their `WorkItem.Complexity` is an `*int` (`mcp/client.go`), so decoding an item that carries `"complexity":"high"` fails, and `get_items` and `find_items` fail on that item. Right after the migration no item has a level, so this starts only when someone sets one. The release note says to rebuild and update all three with the API.
  - an old web bundle still open in a browser, whose complexity controls send numbers (400) until it reloads.
- Times, toolchains and the rest of the root rules apply unchanged.
- The MCP definition-size test (`TestToolDefinitions_FitTheSizeTarget`, `const maxDefinitionBytes` in `mcp/server_test.go`) will fail when the schemas grow. Raising the ceiling by what this change adds is the precedent (ADEVT-644, 703, 1055).
- Every user-visible string goes in all nine locales (`web/src/i18n/{ar,de,en,es,fr,ja,ko,pt,zh}.json`).

## Approaches

- **A. A dropdown over global `complexity/low…xhigh` labels.** Filtering, chips and MCP setting come free with labels. Costs: a "one per item" rule the API would have to enforce, no order to sort by, and the numeric field removed (ADEVT-1125). Not chosen: the owner wants complexity separate from labels.
- **B. Its own pick-one field, like priority. Chosen by the owner.** One value and the low-to-xhigh order are guaranteed by the column. Costs: the breaking API change above, and list, card, MCP and assistant support has to be built, since complexity reaches almost none of those surfaces today.
- **C. A general pick-one attribute system** (definitions plus options, used by complexity and later size). Dropped: new tables and a settings screen for two attributes.

## Design

### What the owner decided

- Option B: a field of its own, like priority, kept rather than removed.
- The levels: `low`, `medium`, `high`, `xhigh`, fixed and the same in every project.
- Existing numbers get no automatic mapping. The owner re-sets them by hand.
- Agents can set it.
- Where it shows (tier 3): the item page, lists (column, sort, filter, URL, saved searches), board and mobile cards, graph cards, transition-action placeholders and the assistant's context.

### Storage (migration `000106`)

- **Up:**
  - `work_items.complexity` becomes `TEXT`, nullable, with `CHECK (complexity IN ('low','medium','high','xhigh'))`.
  - Every existing value is cleared. First the migration records one `complexity_cleared` event per item that had a value: `field_name` `complexity`, `old_value` the number, `new_value` null, `actor_id` null (a system event). Then the conversion runs with `USING NULL`. The item's activity then shows "Complexity cleared (was 3)", which tells the owner what to re-set.
  - `projects.allowed_complexity_values` is dropped.
- **Down:** the column goes back to a nullable `INTEGER` (values cleared again, `USING NULL`), the CHECK goes, and `projects.allowed_complexity_values INTEGER[]` comes back empty. The down is lossy; the up's events stay.
- **Go model:** `model.WorkItem.Complexity` becomes `*string`, with constants `ComplexityLow`, `ComplexityMedium`, `ComplexityHigh` and `ComplexityXHigh` beside the priority constants in `api/internal/model/workitem.go`, and an `isValidComplexity` like `isValidPriority`. `model.Project.AllowedComplexityValues` goes.

### API

- **Item responses:** `complexity` is one of the four words. When unset it keeps today's shape (the key is omitted, `omitempty`).
- **Create** (`POST …/items`, which MCP's `create_items` also uses for sub-items): `complexity` is optional. A level sets it. Anything else, a number included, is a 400 whose message names the four levels. Unset by default. The sub-items route (`POST …/items/{n}/sub-items`) and the portal's ticket create don't take it: a sub-item made there starts unset, and the portal is out of scope.
- **Update** (`PATCH …/items/{n}`): a level sets it, JSON `null` clears it (as today), anything else is a 400 naming the levels. Events as today: a set records `recordFieldChange(…, "complexity", old, new)` (event `complexity_updated`) with the level words; a clear records `complexity_cleared`.
- **List filter:** `complexity=<level>[,<level>…]` on the per-project list, the global items list and the shared parser (`parseWorkItemListFilter`). `none` matches items with no complexity, like the `milestones` filter's `none`, and combines with levels (`complexity=none,low`). An unknown value is a 400 (unlike priority's filter, which matches nothing). Follow `docs/claude/adding-a-work-item-filter.md` for every place a filter passes through.
- **Sort:** `sort=complexity`, added to `isValidSortField`. `order=asc` gives low, medium, high, xhigh; `desc` the reverse. Unset items sort last in both directions. The sort value must never be NULL, because `WorkItemRepository.List`'s cursor pagination compares `(sortCol, wi.id)` tuples and skips the cursor when the cursor row's value is NULL. So, as `sla_target_at` does with `COALESCE`, the sort column is a rank (`CASE wi.complexity WHEN 'low' THEN 1 … WHEN 'xhigh' THEN 4 ELSE <sentinel> END`) whose unset sentinel flips with the direction: 5 ascending, 0 descending. A handler or repository test pages through a sorted list with unset items on both sides of a page boundary.
- **Saved searches:** `SavedSearchFilters` (Go and TS) get a `complexity` field.
- **Projects:** `allowed_complexity_values` leaves the project response. A project update that carries the key at all (a list, `[]` or `null`) is a 400 that says the setting was removed. Only the settings page's complexity section ever sent it, and every other project save sends just its own fields, so no current client echoes it back.
- **Sub-items:** a new sub-item (and a checkbox sub-item) starts with no complexity. It does not copy the parent's, as priority does: the parts of an item aren't as hard as the whole.
- **Split:** each new item copies the original's complexity, as today. The check against the project's allowed list goes with the list.
- **Watchers:** a complexity change does not notify watchers, as today.

### Web

- **Levels and strings:** a `COMPLEXITIES = ['low','medium','high','xhigh']` constant in one place, labels from `workitems.complexities.<level>`. English: Low, Medium, High, Extra high.
- **Item page:** `DetailSidebar`, `WorkItemForm` (both layouts) and `CreateWorkItemModal` show a Complexity `<Select>` with a "None" first option and the four levels. The number input, its validation, `MAX_COMPLEXITY`, the `allowedComplexityValues` props and their callers in `WorkItemDetailPage` and `CreateWorkItemModal` go.
- **Badge:** a `ComplexityBadge` (`web/src/components/workitems/ComplexityBadge.tsx`) modelled on `PriorityBadge`, including its `list` variant that sizes every badge to the widest label. One colour for every level (`indigo`, which no priority uses), with filled bars for the level, so it never reads as priority:

  ```
  priority     complexity
  [ High ]     [ ▮▮▮▯ High ]
  [ Low  ]     [ ▮▯▯▯ Low  ]
               (nothing when unset)
  ```

  Its tooltip says "Complexity". It renders nothing when unset.
- **Activity timeline:** `ActivityTimeline`'s `translatedFields` gets `complexity: 'workitems.complexities'`, so new events show "Low"…"Extra high". Old events and the migration's event hold numbers, which already fall back to the raw value (`defaultValue`).
- **Lists:** a Complexity column in `useWorkItemColumns` (sortable, the `list` badge), a Complexity sort option and a Complexity multi-select filter with a "Not set" option in `WorkItemFilters` (both the desktop bar and the mobile modal; the prop defaults to `[]` and hides the control), and the URL and saved-search plumbing in `projectItemsParams.ts`, `globalItemsParams.ts`, `useGlobalItemsFilters.ts` and `scope.ts` (`ALWAYS_CARRIED`). The URL parse in both params files keeps only the four levels and `none` and drops anything else, as `parseDependency` does for `dependency`, so a hand-edited URL can't send a value the API rejects with 400. The watchlist and queue pages, which reuse `WorkItemFilters` and their own columns, don't get it.
- **Cards:** the badge on `WorkItemBoard` cards and `WorkItemMobileCard`, after the priority badge, only when set.
- **Graph:** `complexity` added to the graph's field union (`web/src/utils/workItemGraphData.ts`) and to `GraphNode`, and the badge on `GraphSelectionCard` beside the priority badge. Not on the small zoom card, the legend or the node paint, which carry priority as a single mark (`priorityMark`) and have no room for a second.
- **Project settings:** the complexity section of the Work Items tab, its state and its strings go.
- **Strings:** new `workitems.complexities.*`, a table header, a sort label, filter strings ("All complexities", "Not set"), in all nine locales. The removed settings and validation keys go from all nine.

### Placeholders, assistant and search index

- **Transition-action placeholders:** `complexity` added to `TransitionActionPlaceholders` (`api/internal/model/transition_action.go`) and `ITEM_PLACEHOLDERS` (`web/src/utils/transitionActions.ts`). The fill in `service/transition_prompt.go` gives `""` when unset.
- **Assistant:**
  - `complexity` is added to `LIST_FILTERS` (`web/src/utils/assistantContext.ts`), `preambleFilterKeys` and `savedSearchFilterText` (`service/assistant_preamble.go`).
  - The item tag line (`service/assistant_tags_render.go`, from `repository/assistant_tag.go`) adds ` · Complexity: high` when set.
  - `complexity` is added to the allowed argument names of `create_items` and `update_items` in `api/internal/assistant/unattended.go`.
- **Search index:** `service/indexer.go` adds `Complexity: <level>` to an item's indexed text when set.
- **No `complexity:` search-box qualifier.** Priority has none either (`ParseSearchQualifiers` handles only `parent:`, `has:` and `is:`); the list filter covers it.

### MCP (`mcp/`)

- `get_items`: the `Complexity` line shows the level when set, as today.
- `create_items`: optional `complexity`, one of the four levels. A sub-item doesn't inherit it.
- `update_items`: `complexity`, a level or `'none'` to clear, the convention `due_date` and `milestone` use.
- `find_items`: a `complexity` filter (an array whose enum is the four levels plus `none`), `complexity` in the sort enum, and the level in each result line when set.
- `client.go`: `Complexity *string`, and the field on the create and update bodies.
- Raise `maxDefinitionBytes` in `mcp/server_test.go` by what the schemas add.

### Docs

- `README.md:41`: complexity becomes "named complexity levels".
- `docs/overview.md`: wherever it lists the list filters, add complexity.
- `docs/ARCHITECTURE.md:1741`: the graph card's badges include complexity.
- `RELEASE_NOTES.md`: a new top entry that names the breaking API change, the cleared values, and that the loom host's `weaver-mcp`, the assistant image and MCPB bundles must be rebuilt with the API. It includes the query an operator runs before upgrading to list the items that had a value: `SELECT p.key || '-' || wi.item_number, wi.complexity FROM work_items wi JOIN projects p ON p.id = wi.project_id WHERE wi.complexity IS NOT NULL`.

### Tests

- **API:** handler tests that send the requests: create and update with each level, with a number (400), and with null (clear); the list filter with levels and `none`, and an unknown value (400); `sort=complexity` order with unset last; a project update with `allowed_complexity_values` (400). Service tests replace the five complexity tests and the two project ones; `TestSplit_DropsDisallowedComplexity` becomes a copy test. A repository or migration test checks the CHECK constraint and the migration's events.
- **MCP:** handler tests for each tool's new parameter, including `'none'` on update and the find filter.
- **Web:** Vitest for the URL and saved-search round trip of the filter, the timeline's translated values, and the placeholders list.
- **E2E:** set complexity from the sidebar and see it in the list column, sort and filter by it, save and re-select a search that holds it (the guide's "what the gates won't tell you"), and see the badge on a board card. `settings-tabs.spec.ts`'s complexity case goes.

### Calls the author made (not the owner's)

The owner can overturn any of these at review:

- Unset by default, and a "None" choice in every dropdown.
- The migration's per-item `complexity_cleared` system events, which keep the old numbers visible.
- New sub-items start unset; split copies; watchers aren't notified.
- The filter's `none` option, and a 400 for an unknown filter value.
- No `complexity:` search qualifier, because priority has none.
- The badge's look: one colour (`indigo`) and level bars, nothing when unset.
- The graph shows it on the selection card only. The watchlist and queue pages don't get it.
- Complexity in the search index, the assistant's item tag line and `find_items` result lines.
- A 400 for any `allowed_complexity_values` key on a project update.
- English "Extra high" for `xhigh`.

### Left to the builder

- The constraint name, the migration's exact SQL and whether the conversion needs a separate `DROP DEFAULT`.
- Where the shared `COMPLEXITIES` constant and badge glyphs live, and the exact Tailwind for the bars.
- The wording of the new strings in the eight non-English locales.
- The order of the complexity column among the list's columns (after priority is the default).
- Whether `mcpb/manifest.json`'s `version` moves, following what the repo's history does when the MCP tools change.
