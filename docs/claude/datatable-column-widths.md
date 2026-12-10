# A fixed-width column that squeezes the Title column

**Symptom:** after a column is added to a `DataTable`, the Title column shrinks to a few characters, or its badges overflow, on a 1280px desktop with the namespace sidebar open. A 1440px or wider screen looks fine.

**Cause:** `DataTable` renders `table-fixed` (`web/src/components/ui/DataTable.tsx`), so every column with a width class (`w-20`, `w-[110px]`) keeps exactly that width and the one flexible column, Title, gets what is left. With the sidebar open the content area at 1280px is about 948px wide, so each new fixed column comes straight out of Title.

**Rule:** when adding a column to a table that has a Title column (`web/src/components/workitems/useWorkItemColumns.tsx`), sum the fixed widths and leave Title room for its text and badges at about 948px. Check it by eye at 1280px with the sidebar open. Drop low-value columns on narrower desktops with `hiddenBelow` (`'xl'` or `'2xl'`) instead of shrinking Title.

A badge in the Title cell should collapse by a container query on the cell, not by a viewport breakpoint: the cell's width depends on the sidebar and the fixed columns, so a `lg:` or `xl:` variant is wrong for the same viewport with the sidebar open or shut. The title row in `web/src/components/workitems/useWorkItemColumns.tsx` is an `@container`, and the label chips (`LabelChips` with `collapsible`) become colour dots under 20rem of it (`@max-[20rem]:` variants), so the title keeps its width.

## What the gates won't tell you

Lint, typecheck and Vitest pass whatever the widths, since Vitest has no DOM. Only a screenshot at the narrow desktop width, or an E2E assertion that the title link is visible at 1280px, shows the squeeze.
