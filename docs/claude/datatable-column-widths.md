# A fixed-width column that squeezes the Title column

**Symptom:** after a column is added to a `DataTable`, the Title column shrinks to a few characters, or its badges overflow, on a 1280px desktop with the namespace sidebar open. A 1440px or wider screen looks fine.

**Cause:** `DataTable` renders `table-fixed` (`web/src/components/ui/DataTable.tsx`), so every column with a width class (`w-20`, `w-[110px]`) keeps exactly that width and the one flexible column, Title, gets what is left. With the sidebar open the content area at 1280px is about 948px wide, so each new fixed column comes straight out of Title.

**Rule:** when adding a column to a table that has a Title column (`web/src/components/workitems/useWorkItemColumns.tsx`), sum the fixed widths and leave Title room for its text and badges at about 948px. Check it by eye at 1280px with the sidebar open, and at 640, 768 and 1024px, where the sidebar shows too and the fixed columns can leave Title no width at all: SLA and Updated carry a `hiddenBelow` from `xl` for that reason. Drop low-value columns on narrower desktops with `hiddenBelow` instead of shrinking Title.

**A breakpoint alone knows the window, not the table.** The Large font size makes every `rem` width wider, and the dock and the sidebar take their room from the table, so a column that fits at 1280px leaves Title one letter there (Large) or nothing (the dock open). A key with a width after the slash (`hiddenBelow: 'xl/46rem'`) hides the column while the table is narrower than that as well: a container query, whose `rem` follows the font size, on the wrapper `DataTable` then makes an `@container`. The work item tables show SLA from `'xl/46rem'`, Updated from `'xl/52rem'`, Complexity from `'2xl/59rem'` and Assignee from `'2xl/70rem'`. A sum of the fixed widths plus about 5rem for Title gives the number for a new one.

**A column that hides takes its sort with it.** The Sort button of `web/src/components/workitems/WorkItemFilters.tsx` (`sortHidden`) stays until every header that sorts is there: to `xl`, to `2xl` where the list sorts by complexity or the font size is Large, and at any width beside the dock. A new column with a later `hiddenBelow` moves that too.

A badge in the Title cell should collapse by a container query on the cell, not by a viewport breakpoint: the cell's width depends on the sidebar and the fixed columns, so a `lg:` or `xl:` variant is wrong for the same viewport with the sidebar open or shut. The title row in `web/src/components/workitems/useWorkItemColumns.tsx` is an `@container`, and the label chips (`LabelChips` with `collapsible`) become colour dots under 20rem of it (`@max-[20rem]:` variants), so the title keeps its width. The agent, blocked, parent, sub-item count and repository badges beside it shrink to their icon at the same width.

**The work item tables take their widths from `ITEM_COLUMN_CLASS`** (`web/src/components/workitems/useWorkItemColumns.tsx`): the project's, the queue's and the watchlist's lists and the lists across projects. Change a width there, never in one page. Each fits its longest content in the nine languages, so a wider badge is measured in German and at the Large font size before the number changes. Two things are shortened instead: a status longer than its cell ("Waiting on Customer") ends in an ellipsis with its name on the tooltip (`StatusBadge` with `inCell`), and a sortable header's label does so before its arrow leaves the cell, or wraps where the column's class allows it. `test/e2e/tests/workitems/complexity.spec.ts` pins SLA and Updated, and `test/e2e/tests/workitems/labels.spec.ts` the least width a title keeps. The inbox's own table (`web/src/pages/InboxPage.tsx`) repeats the widths and the container queries by hand.

## What the gates won't tell you

Lint, typecheck and Vitest pass whatever the widths, since Vitest has no DOM. Only a screenshot at the narrow desktop width, or an E2E assertion that the title link is visible at 1280px, shows the squeeze.

## A hidden column

`DataTable` puts the hide class of `hiddenBelow` and `hiddenOnMobile` on a column's cells as `hidden xl:table-cell` (or `2xl:`, `sm:`, `xl:@min-[46rem]:`), and on its `<col>` as `hidden xl:table-column`. A `<col>` that became `display: table-cell` at the breakpoint stops counting as a column, and every `w-*` after it lands one column to the left and squeezes the flexible column (seen at 1280px with a `hiddenBelow: 'xl'` column).

**Write both classes as whole literals** (`HIDDEN_BELOW` in `web/src/components/ui/DataTable.tsx`), a new width as a new entry. Tailwind v4 emits only classes it finds spelled out in the source, so `mobileHideClass(col).replace('table-cell', 'table-column')` builds `2xl:table-column` at runtime and the stylesheet never holds it: the `<col>` stays `hidden` at every width, which is the same shift as before. Check a change here in the built CSS or at 1600px: `test/e2e/tests/workitems/complexity.spec.ts` (`at 1600px the column has its width and the columns after it keep theirs`) reads the SLA and Updated header widths there.

The Complexity column is the worked example of the Rule: its header and badge need about 140px, so it is hidden below `2xl` and a list at 1280px with the sidebar open shows none. `test/e2e/tests/workitems/labels.spec.ts` (the narrow Title cell) and `test/e2e/tests/navigation/global-view-namespaces.spec.ts` (a click on a title that no other badge covers) failed in the full suite when it was always shown. An E2E spec that looks for the column sets a 1600px viewport first.

## A cell that wraps

`DataTable` gives every cell `whitespace-nowrap overflow-hidden` (`web/src/components/ui/DataTable.tsx`), so text in a cell never wraps, whatever its own classes say: a `line-clamp-*` or `break-words` alone shows one line, cut without an ellipsis. Text that should wrap (a CI run's title under its label in `web/src/components/ci/CIRunsView.tsx`) carries `whitespace-normal` too. `at 1280 px the title is not cut` in `test/e2e/tests/projects/github-ci-page.spec.ts` checks the wrapped title by its `scrollWidth` and `scrollHeight`.
