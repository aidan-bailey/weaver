# Adding a work item field

**Symptom:** a new field (a pick-one like priority or complexity) shows on the item page but not in the list, a card, the assistant's context, a prompt placeholder or MCP. Or it sorts wrongly across pages, or a saved search drops it.

**Cause:** one field passes through the places below in two Go modules (`api/` and `mcp/`) and the web app, and almost none of them fail to compile when one is missed. Complexity (ADEVT-10, `docs/superpowers/specs/2026-12-15-complexity-levels-design.md`) is the worked example: an optional level (`low`, `medium`, `high`, `xhigh`) that reaches every place below.

**Rule:** decide first which of these places the field needs (the spec's "Where it shows" list), then change each in one branch.

## Procedure

API (`api/`):
1. **Model and storage:** a constant per value, an `IsValid…` check and the `*string` field on `model.WorkItem` (`api/internal/model/workitem.go`); a nullable column with a `CHECK` over the values, through `make migrate-new`. Unset is NULL in the database and omitted from the JSON (`omitempty`), never a default value.
2. **Create and update:** the handler binds the field, the service validates it with `model.NewKeyedError(model.ErrValidation, "<field>_invalid", …)`, and the repository's insert, update and scan list it (`api/internal/repository/workitem.go`). Clearing is JSON `null` on a PATCH, and records a `<field>_cleared` event beside `recordFieldChange`'s `<field>_updated`. The error key goes in every locale file in `web/src/i18n/`.
3. **List filter, sort and saved search:** follow [`adding-a-work-item-filter.md`](adding-a-work-item-filter.md) for the filter, its `none` sentinel and `model.SavedSearchFilters`. A sort value goes in `isValidSortField` and in the sort switch of `WorkItemRepository.List`.
4. **Transition-action placeholders:** the name in `model.TransitionActionPlaceholders` (`api/internal/model/transition_action.go`), the fill in `api/internal/service/transition_prompt.go` (`""` when unset), and `web/src/utils/transitionActions.ts`. These move together with `promptGrammarSentence` per the pairing rule in `api/CLAUDE.md`. The admin form checks prompts, policies and skill names with its own copy (`tokenizePrompt`), while on the server saving and rendering share `parsePromptTemplate`; `web/src/utils/transitionActions.test.ts` pins the client's copy, not its agreement with the Go code, so a change to the grammar needs a look at both sides by hand.
5. **Assistant:** the field in `LIST_FILTERS` (`web/src/utils/assistantContext.ts`), in `preambleFilterKeys` and `savedSearchFilterText` (`api/internal/service/assistant_preamble.go`), and on the item tag line (`api/internal/service/assistant_tags_render.go`, fed by `api/internal/repository/assistant_tag.go`). An unattended run may set it only if the field's name is in `createItemsFields` and `updateItemsFields` (`api/internal/assistant/unattended.go`, checked by `DecideUnattended`).
6. **Search index:** one line in the item's indexed text (`api/internal/service/indexer.go`).

MCP (`mcp/`, its own module):
7. `WorkItem` in `mcp/client.go` and the create and update bodies; `get_items` output; `create_items`, `update_items` (a value or `'none'` to clear) and `find_items` (a filter array whose enum includes `none`, and the sort enum) in `mcp/tool_*.go`. Their schemas grow, so raise `maxDefinitionBytes` in `mcp/server_test.go` by what they added and extend its history comment, as ADEVT-644, 703, 1055 and 10 did. Follow [`adding-an-mcp-tool.md`](adding-an-mcp-tool.md) for anything else a tool change touches.

Web (`web/`):
8. **Types and strings:** `web/src/api/workitems.ts`, `web/src/api/savedSearches.ts`, and every label, header, sort name and error in every locale file in `web/src/i18n/`.
9. **Edit controls:** the sidebar (`web/src/components/workitems/DetailSidebar.tsx`), `WorkItemForm` (both layouts) and `CreateWorkItemModal`.
10. **Lists:** a sortable column in `web/src/components/workitems/useWorkItemColumns.tsx`, the sort option and the filter control in `WorkItemFilters` (desktop bar and mobile modal), and the URL plumbing of the filter guide.
11. **Cards:** a badge on the board card and `WorkItemMobileCard`, and on `web/src/components/workitems/graph/GraphSelectionCard.tsx`. The graph's field union (`web/src/utils/workItemGraphData.ts`) and `GraphNode` (`web/src/utils/workItemGraph.ts`) carry the value to it.
12. **Activity:** a field whose values are translated goes in the table of `web/src/utils/activityValues.ts`, and its name in `activity.fields.<field>` of every locale, so events show "High" and not `high`. Events written before a field changed type keep their old values, which must show as stored.

Tests: a handler test per request shape, `TestDB_*` for the sort and filter SQL, an MCP tool test per tool, Vitest for the URL round trip, and an E2E spec for the UI flows (model: `test/e2e/tests/workitems/complexity.spec.ts`).

## Traps

- **An optional sort value must never be NULL under cursor pagination.** `WorkItemRepository.List` compares `(sortCol, wi.id)` tuples and skips the cursor when the cursor row's value is NULL, so a page boundary among unset items restarts the list from the top and repeats items. Sort by a rank column (`CASE … ELSE <sentinel> END`) whose unset sentinel flips with the direction, as complexity does (5 ascending, 0 descending). **Enforced** by `TestDB_WorkItemList_SortByComplexityPagesThroughUnset`.
- **`TestRenderTransitionPrompt_EveryPlaceholderRenders` needs the fixture item to carry the field.** It fails a placeholder that renders `""`, and an unset field does, so a new placeholder fails it until `newTPFixture` (`api/internal/service/transition_prompt_test.go`) gives the item a value. Pair it with a test that an unset field renders `""`, as `TestRenderTransitionPrompt_UnsetComplexityIsEmpty` does.
- **A sidebar select has no accessible name.** `Field` in `web/src/components/workitems/DetailSidebar.tsx` draws a `<label>` that is not tied to its `<select>`, so `getByRole('combobox', { name })` finds nothing there; an E2E spec takes the select after the label text (`panel.getByText('Complexity', { exact: true }).locator('xpath=following::select[1]')`).
- **The activity timeline's diff rows read `+High` and `−High` (a plus or a U+2212 minus before the text).** `getByText('High', { exact: true })` matches nothing there, and the unprefixed text also matches the sidebar's `<option>`s.
- **Changing a field's type breaks every MCP binary built before it.** Their decoder fails on the new JSON shape, so `get_items` and `find_items` fail on an item that carries a value. The release note names the loom host's `weaver-mcp`, the assistant image and the MCPB bundle as rebuilt with the API.

## What the gates won't tell you

No gate walks this list. A missed place fails silently: a saved search that drops the field, a placeholder that renders empty, an assistant that cannot see the filter. Only the E2E spec's saved-search round trip and the placeholder test catch two of them; read the list against the diff.
