# A tab in the Agents workspace's side panel

**Symptom:** a new tab's reload button reloads the diff or is named for another tab, its label reads "Changes", or its body is empty. Or an E2E spec at 1440 px waits for the new tab and times out, and the page snapshot shows the header's buttons (`Design`, `Changes`) with no panel beside the chat.

**Cause:** the panel grew from two tabs, so several places pick by tab name and some still end in a fallback branch. A new `PanelTab` name type-checks in all of them and lands in another tab's branch. Separately, a tab existing does not open the panel: with no choice made, `panelOpen` (`web/src/utils/agentPanel.ts`) opens it only while the session has a mockup or changed lines, and `selectedTab` never selects a tab the user did not pick unless it is Mockup or Changes (Design, Plan and Jobs are only ever picked, and jobs never open the panel either). A real session that wrote a document has changed lines; the loom stub's session has none until a spec sets a diff.

**Rule:** when adding a tab, edit every site below and name the new tab in each branch; in a spec that asserts a tab beside the chat, give the stub session changed lines first.

## Adding a tab

1. `web/src/utils/agentPanel.ts`: the `PanelTab` type, the fact the tab depends on in `PanelFacts` and `panelFacts` (the literal for a null held view too), and its place in `panelTabs`' order (mockup, design, plan, changes, jobs; Changes and Jobs are always there while the session is live). Leave `selectedTab` and `panelOpen` alone unless the tab is meant to take the selection or open the panel, as only a mockup does (`afterMockupAppeared`). Cover the order and the "never selected unpicked" case in `web/src/utils/agentPanel.test.ts`.
2. `web/src/components/agent/AgentSidePanel.tsx`: four switches on the tab — `reload`'s query key, the reload button's label, the tab's label, and the body under `role="tabpanel"`. The body is mounted only while its tab is selected.
3. `web/src/components/agent/AgentItemHeader.tsx` (`panelButtons`) and `web/src/pages/AgentWorkspacePage.tsx`, which builds them: below `xl` the panel sits behind the header's buttons, so a tab without a button can't be reached there. A button shows only while its tab has something to open: Mockup with a mockup, Design and Plan with a document of the kind, Jobs with any job (`jobsButton`), Changes always, so a session with only a document shows Design and Changes.
4. Root the body's query key outside `projects` and outside `agentSessionQueryKey`, and build it with the pane's namespace, as `agentDocumentQueryKey` (`web/src/utils/agentDocuments.ts`) does; [`session-written-html.md`](session-written-html.md) says why, and how to relay the loom route behind it without ending the session's row on a 404.
5. Add the strings to every locale file in `web/src/i18n/`; a label that is the same word as English in a language ("Plan" in German) goes in `SAME_VALUE_ALLOWED` (`web/src/i18n/i18n.test.ts`).

## Traps

- **In a spec, open the panel before asserting a tab at `xl` and wider.** Call `setStubDiff` (`test/e2e/lib/loom.ts`) with a one-file diff before the `goto`, as `openThePanel` does in `test/e2e/tests/workitems/agents-workspace-documents.spec.ts`; a stub mockup opens it too, but then Mockup is the selected tab. Below `xl` no diff is needed: assert the header's button instead.
- **Assert a tab's absence only after the session read that would have carried it.** Arm `page.waitForResponse` for the session's GET before the `goto` and await it, or assert a sibling tab first; otherwise "no Plan tab" passes while the request is still in flight.
- **Click the tab before asserting its body.** A document tab is never selected on its own, so the body is not in the page until the click.

## What the gates won't tell you

Lint and typecheck pass with a new tab name falling into another tab's branch, because a switch that ends in a fallback (the reload label's last arm, any new `else`) accepts every name. Vitest has no DOM, so no unit test draws the panel: only an E2E spec that clicks the tab and reads its body, its label and the reload button's name sees the mistake.
