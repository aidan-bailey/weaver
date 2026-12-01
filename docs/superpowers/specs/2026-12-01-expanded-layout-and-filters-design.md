# Expanded Default Layout, Centered Narrow Pages & Unclipped Filter Bar

## Intent & Why
On desktop, Weaver's default `'centered'` layout (`max-w-7xl`) shares its width with the left sidebar (`AppSidebar`), leaving work-item tables, boards, and detail views horizontally cramped while equal-width `flex-1` dropdowns in `WorkItemFilters` clip labels like `Milestone` and `Repository` to `Milest...`. Switching to `'expanded'` fixes the horizontal squeeze for dense views, but narrow settings/reading pages (`max-w-3xl` / `max-w-4xl` / `max-w-xl`) stay pinned left against the sidebar with empty space on the right, and narrower desktop viewports (1024–1366px) still clip filter labels.

## Goals, Non-Goals & Anti-Goals
- **Goals:**
  - Make `'expanded'` the default layout for new users/sessions while preserving any user's saved `'centered'` preference.
  - Horizontally center narrow config/reading pages inside the main content area so they look balanced in `'expanded'` mode.
  - Prevent desktop filter labels in `WorkItemFilters` from clipping at any desktop viewport width (`lg+`) or locale length.
- **Non-goals:**
  - Changing the root font-size scale (`ThemeContext.tsx`), sidebar widths (`AppSidebar.tsx`), or `DataTable` column definitions.
  - Removing the `'centered'` vs `'expanded'` preference toggle in `AppearancePage.tsx`.
  - Changing mobile (`< lg`) filter modal behavior.
- **Anti-goals:**
  - Hiding existing desktop filters behind an extra click on wide screens.
  - Breaking existing `MultiSelect` callers that rely on explicit widths (e.g., `DirectoryUsersTab` `w-44` or full-width mobile modals) or breaking E2E filter selectors.

## Constraints
- Existing users with a saved `'centered'` preference in `localStorage` or the user preferences API must keep `'centered'`.
- `test/e2e/tests/preferences/layout.spec.ts` currently asserts `'centered'` as the default and resets back to `'centered'` at the end; it must be updated to reflect the `'expanded'` default.
- No new UI strings or API/schema changes are required.

## Approaches Considered

1. **Content-sized triggers in a wrapping flex row (Picked):** Drop `flex-1 min-w-0` on `WorkItemFilters` desktop dropdowns so each `MultiSelect` sizes naturally to fit its label, count badge, and chevron (`shrink-0`); bound `SavedSearchSelector` with a `max-w-[15rem]` so long saved search names truncate cleanly; group trailing actions (`Save`, `Clear`, `Refresh`) on the right with `ml-auto`; allow `flex-wrap` when the viewport is too narrow.
   - *Trade-off:* Wraps to 2 rows (~44px taller) on narrow desktop widths (1024–1280px) when all 7 filters are present.
   - *Why picked:* Eliminates clipping across all desktop widths and locales, stops stretching short labels like `Type` across wide monitors, keeps every filter one click away, and keeps existing E2E selectors intact.
2. **Single-row primary filters + "More filters" popover:** Keep 4 core filters inline and move Type, Milestone, and Repository into a popover.
   - *Trade-off:* Guarantees single-row height, but adds an extra click on wide monitors and breaks direct filter E2E flows.
3. **Tightened single-row + raise mobile-modal breakpoint to `xl`:** Tighten padding/gaps and keep `flex-nowrap`, switching to the mobile modal below `1280px`.
   - *Trade-off:* Strips inline filters from 1024–1279px laptops/split windows and remains fragile to future filters or longer translations.

## Decided Design

### 1. Default layout → `'expanded'` (User-decided)
- Change `getStoredLayout()` fallback in `web/src/contexts/LayoutContext.tsx` from `'centered'` to `'expanded'`.
- Keep the `'centered'` / `'expanded'` selector in `web/src/pages/AppearancePage.tsx` (builder may optionally order `'expanded'` first or keep existing card order).

### 2. Center narrow pages (User-decided list; centering mechanics are our call)
- Add `mx-auto` to the narrow outer containers on these pages (in both layout modes — our call, for pure-CSS consistency with no layout-mode branching):
  - **Project (`max-w-3xl` / `max-w-4xl`):** `ProjectWorkflowsPage`, `ProjectOverviewPage`, `ProjectSettingsPage`, `MilestonesPage`, `MilestoneDashboardPage` (`max-w-4xl`), `QueuesPage`, `QueueSettingsPage`, `TeamsPage`.
  - **System Admin (`max-w-3xl`):** `SystemWorkflowsPage`, `SystemGeneralPage`, `SystemFeaturesPage`, `SystemIntegrationsPage`, `SystemAuthenticationPage`, `SystemAPIKeysPage`.
  - **Preferences & Namespaces:** `PreferencesPage` (`max-w-3xl`), `NamespaceSettingsPage` (`max-w-3xl`), `NamespaceCreatePage` (`max-w-xl`).
- **Keep full-width:** `WorkItemListPage`, `QueueWorkItemsPage`, `WatchlistPage`, `InboxPage`, `ProjectListPage`, `WorkItemDetailPage`, `SystemDirectoryPage`, `SystemRepositoriesPage`.
- **Our call on `TeamDetailPage`:** Leave `TeamDetailPage` flush-left so its header, full-width `Tabs` bar, and 70/30 `OncallTab` calendar stay visually aligned across tabs.

### 3. Desktop filter bar (`Approach 1`, User-decided)
- In `web/src/components/workitems/WorkItemFilters.tsx` (`hidden lg:flex`):
  - Use `flex-wrap items-center gap-2` instead of a single non-wrapping row of `flex-1 min-w-0` slots.
  - Wrap `leadingContent` and each `MultiSelect` filter in `shrink-0` so triggers size to fit their full label, count badge, and chevron without clipping.
  - Wrap `savedSearchSelector` in `shrink-0 max-w-[15rem]` so default `"Saved search"` never clips while long custom search names truncate gracefully.
  - Group `onSave`, `onClearFilters`, and `trailingContent` inside a `ml-auto flex items-center gap-2 shrink-0` trailing container so actions stay right-aligned whether the bar is 1 or 2 rows.
- Keep `MultiSelect` (`web/src/components/ui/MultiSelect.tsx`) button `w-full` and dropdown `min-w-[180px]` so explicit-width callers (`DirectoryUsersTab`, mobile filter modal) are unaffected, and ensure the trigger label has `whitespace-nowrap` alongside `truncate` so unconstrained flex items report full intrinsic width.

## Left to the Builder
- Verify exact wrapper placement on `PreferencesPage`, `NamespaceSettingsPage`, and `NamespaceCreatePage` (where `flex-1 min-w-0 max-w-*` currently sits directly on the flex sibling of the sidebar) so `mx-auto` centers cleanly inside the space to the right of the sidebar.
- Confirm `MultiSelect` dropdown menus don't overflow the right viewport edge when a filter sits near the right side of a wrapped row.
- Update `test/e2e/tests/preferences/layout.spec.ts` for the `'expanded'` default and add E2E assertions verifying narrow-page centering and unclipped filter labels.
