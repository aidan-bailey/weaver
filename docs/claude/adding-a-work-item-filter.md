# Adding a work item list filter

**Symptom:** a new filter works on the list page but disappears from a saved search after it is saved and re-selected. Or it filters the list but doesn't survive a reload, or never shows up in the API request at all.

**Cause:** one filter passes through about ten places in two languages. A missing step usually fails silently:
- `model.SavedSearchFilters` is a typed Go struct, so an unknown JSON key is dropped when the saved search is stored.
- `FILTER_PARAMS` drives the list page's URL and saved-view state, so a field left out of it never reaches the URL.

**Rule:** add a filter in every place below, in one change.

## Procedure

API (`api/`):
1. `model.WorkItemFilter` (`api/internal/model/workitem.go`): the filter fields. Use a `…None bool` field for a "none" option.
2. `WorkItemRepository.List` (`api/internal/repository/workitem.go`): the SQL condition through `qb.add` / `qb.addRaw`. The outer list and count queries alias `work_items` as `wi`; qualify columns that a join could make ambiguous. A filter on a junction table is an `EXISTS (… WHERE x.work_item_id = wi.id …)` subquery.
3. `WorkItemHandler.List` (`api/internal/handler/workitem.go`): parse the query param. Copy the comma-separated `milestones` parse, including the `none` sentinel. If the filter replaces an old param, follow the root `CLAUDE.md` deprecation rule: reject a request that uses both with 400.
4. `model.SavedSearchFilters` (`api/internal/model/saved_search.go`): the JSON field, so saved searches keep it.
5. A handler test that sends the query param and checks the filter reaching the repository. `mockWorkItemRepo.lastFilter` in `api/internal/handler/workitem_test.go` records it.

Web:
6. `WorkItemFilter` and `listWorkItems` (`web/src/api/workitems.ts`): the field and the query param. The field name is also the URL key on the list page.
7. `SavedSearchFilters` (`web/src/api/savedSearches.ts`): the same field.
8. `web/src/utils/projectItemsParams.ts`: the URL and saved-search state of the project Items page and both graph pages. Append an array filter to `FILTER_PARAMS`, which `SavedFilter`, `pickSavedFilter`, `urlHasFilterParams`, `parseUrlFilter` and `buildUrlParams` then follow, and add `savedSearchFilter` (what selecting a saved search restores). `selectSearch` in `web/src/hooks/useProjectItemsView.ts` applies `savedSearchFilter`, so it needs no edit for a field `savedSearchFilter` copies.
9. `web/src/components/workitems/WorkItemFilters.tsx`: the prop, the `setArray` key union, `activeFilterCount`, and **both** renders (the desktop bar and the mobile modal).
10. Strings in `en.json` and every locale.

## Traps

- **The watchlist and queue pages reuse `WorkItemFilters`.** Default the new prop to `[]` and hide the control when it's empty, so pages that don't pass the prop show no dead filter.
- **The global Items page has its own URL state.** `GlobalItemsParams` in `web/src/utils/globalItemsParams.ts` (its `LIST_PARAMS`, `parseGlobalItemsParams`, `buildGlobalItemsParams`, `urlHasGlobalItemsParams`, `toGlobalItemFilter`) and the hook `web/src/hooks/useGlobalItemsFilters.ts` (its `filter`, `setFilter` and `clear`, which the global list and graph pages pass to the filter bar) are separate from `FILTER_PARAMS`, so a filter missing there is dropped from the global list's URL and request, and a renamed param left in them is still sent (the API rejects some pairs with 400). A filter both pages offer also goes in `ALWAYS_CARRIED` or the other carry rules of `web/src/utils/scope.ts`, or a project and global scope switch drops it.
- **`listWatchedItems` builds its own params.** A filter meant for the watchlist too needs the param there as well.
- **`FILTER_PARAMS` holds only array filters.** A single-valued filter (one string like `dependency`, or a boolean like `has_problems`) goes into `SavedFilter`, `pickSavedFilter`, `urlHasFilterParams`, `parseUrlFilter`, `buildUrlParams` and `savedSearchFilter` in `web/src/utils/projectItemsParams.ts` by hand; validate the URL value (`parseDependency` in `web/src/utils/dependencies.ts`) so a hand-edited URL can't send a value the API rejects with 400.
- **A filter that is not a plain array of ids is its own parse and its own control.** The label filter is the worked example: three lists (`labels_all`, `labels_any`, `labels_none`) of ids or names, parsed together by `parseLabelFilterList` (`api/internal/handler/workitem.go`) with the deprecated `label` alias folded into `labels_all` (both together is a 400), and a tri-state control (off, include, exclude) with an all/any switch in `web/src/components/labels/LabelFilter.tsx`, whose URL and saved-search handling is `web/src/utils/labelFilter.ts`. Copy that shape, not the `milestones` parse, when a filter has more than one list or more than two states.
- **Agents and the search box are clients too.** The MCP `find_items` tool (`mcp/tool_find_items.go`: its schema, `findItemsArgs` and the query it builds for the project and the global route) needs the param to expose the filter to agents, and an `is:`-style qualifier goes in `api/internal/service/search_qualifiers.go`.
- **A filter that depends on a feature switch is answered empty while the switch is off, and the control shows only while the switch is on or the filter is set.** `has_problems` is the worked example: `WorkItemService.List` and `ListAcross` return an empty list for it with item checks off (so a saved search or a link that holds it matches nothing, not everything), and the pages pass `showProblemsFilter={itemChecksOn || !!filter.has_problems}` to `WorkItemFilters`, so an admin who turns the switch off still sees, and can clear, a filter they set. Answering with the unfiltered list instead would show every item as a match.

## What the gates won't tell you

No test covers a saved search round trip for each filter. Only an E2E spec that saves a search, reloads and re-selects it catches a filter missing from either `SavedSearchFilters`.
