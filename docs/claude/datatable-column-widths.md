# A fixed-width column that squeezes the Title column

**Symptom:** after a column is added to a `DataTable`, the Title column shrinks to a few characters, or its badges overflow, on a 1280px desktop with the namespace sidebar open. A 1440px or wider screen looks fine.

**Cause:** `DataTable` renders `table-fixed` (`web/src/components/ui/DataTable.tsx`), so every column with a width class (`w-20`, `w-[110px]`) keeps exactly that width and the one flexible column, Title, gets what is left. With the sidebar open the content area at 1280px is about 948px wide, so each new fixed column comes straight out of Title.

**Rule:** when adding a column to a table that has a Title column (`web/src/components/workitems/useWorkItemColumns.tsx`), sum the fixed widths and leave Title room for its text and badges at about 948px. Check it by eye at 1280px with the sidebar open, and at 640, 768 and 1024px, where the sidebar shows too and the fixed columns can leave Title no width at all: SLA and Updated carry `hiddenBelow: 'xl'` for that reason. Drop low-value columns on narrower desktops with `hiddenBelow` (`'xl'` or `'2xl'`) instead of shrinking Title.

A badge in the Title cell should collapse by a container query on the cell, not by a viewport breakpoint: the cell's width depends on the sidebar and the fixed columns, so a `lg:` or `xl:` variant is wrong for the same viewport with the sidebar open or shut. The title row in `web/src/components/workitems/useWorkItemColumns.tsx` is an `@container`, and the label chips (`LabelChips` with `collapsible`) become colour dots under 20rem of it (`@max-[20rem]:` variants), so the title keeps its width. The agent, blocked, parent and repository badges beside it shrink to their icon at the same width.

## What the gates won't tell you

Lint, typecheck and Vitest pass whatever the widths, since Vitest has no DOM. Only a screenshot at the narrow desktop width, or an E2E assertion that the title link is visible at 1280px, shows the squeeze.

## A hidden column

`DataTable` puts the hide class of `hiddenBelow` and `hiddenOnMobile` on a column's cells as `hidden xl:table-cell` (or `2xl:`, or `sm:`), and on its `<col>` as `hidden xl:table-column`. A `<col>` that became `display: table-cell` at the breakpoint stops counting as a column, and every `w-*` after it lands one column to the left and squeezes the flexible column (seen at 1280px with a `hiddenBelow: 'xl'` column).

**Write the `<col>` classes as whole literals** (`colHideClass` in `web/src/components/ui/DataTable.tsx`). Tailwind v4 emits only classes it finds spelled out in the source, so `mobileHideClass(col).replace('table-cell', 'table-column')` builds `2xl:table-column` at runtime and the stylesheet never holds it: the `<col>` stays `hidden` at every width, which is the same shift as before. Check a change here in the built CSS or at 1600px: `test/e2e/tests/workitems/complexity.spec.ts` (`at 1600px the column has its width and the columns after it keep theirs`) reads the SLA and Updated header widths there.

The Complexity column is the worked example of the Rule: its header and badge need about 140px, so it carries `hiddenBelow: '2xl'` and a list at 1280px with the sidebar open shows none. `test/e2e/tests/workitems/labels.spec.ts` (the narrow Title cell) and `test/e2e/tests/navigation/global-view-namespaces.spec.ts` (a click on a title that no other badge covers) failed in the full suite when it was always shown. An E2E spec that looks for the column sets a 1600px viewport first.

## A cell that wraps

`DataTable` gives every cell `whitespace-nowrap overflow-hidden` (`web/src/components/ui/DataTable.tsx`), so text in a cell never wraps, whatever its own classes say: a `line-clamp-*` or `break-words` alone shows one line, cut without an ellipsis. Text that should wrap (a CI run's title under its label in `web/src/components/ci/CIRunsView.tsx`) carries `whitespace-normal` too. `at 1280 px the title is not cut` in `test/e2e/tests/projects/github-ci-page.spec.ts` checks the wrapped title by its `scrollWidth` and `scrollHeight`.
