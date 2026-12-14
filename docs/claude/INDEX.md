# docs/claude — task guides for Claude

Procedures shaped for someone (or some agent) actively performing a task in this repo. Each guide is linked from a specific `CLAUDE.md` rule.

A guide belongs here when either:
- A `CLAUDE.md` rule needs more than ~3 lines of supporting context to land safely.
- A task has actual sequential steps (>2) that benefit from a checklist shape.

If you're tempted to add a file because "it might be useful later", don't. Undocumented beats noise.

Each guide's shape: **Symptom**, **Cause**, **Rule**, then the procedure, its traps, and "What the gates won't tell you".

| File | When to read |
|------|-------------|
| [`adding-an-event.md`](adding-an-event.md) | Adding or renaming an async event or a worker task; an email, notification or index update that never happens |
| [`adding-a-locale.md`](adding-a-locale.md) | Adding a language to the web app |
| [`adding-a-page.md`](adding-a-page.md) | Adding a page, a sidebar entry or a sidebar section; a page missing from the Cmd/Ctrl+K palette, or one that 403s from it; a page title that scrolls away |
| [`adding-an-mcp-tool.md`](adding-an-mcp-tool.md) | Adding, renaming or removing an MCP tool; an assistant that asks before a read or writes without asking; an approval card with no list; a prompt naming a tool its server lacks; an outside MCP server or a setting the assistant's processes start with; a chat that keeps a switched-off server |
| [`adding-a-server-log-capture-point.md`](adding-a-server-log-capture-point.md) | Making something Weaver does on its own show up on the Logs page; an action missing from it, recorded twice, filed under no namespace, or carrying text it should not |
| [`assistant-unattended-runs.md`](assistant-unattended-runs.md) | Adding a write or delete tool, or an `update_items` or `create_items` field, to the assistant; a `run_assistant_skill` run that refuses a call its skill needs; changing how a run starts, times out, ends or recovers; a run stuck `running`, ended as `chat_stopped`, or failed twice |
| [`assistant-agents.md`](assistant-agents.md) | Adding a runner tool set or a built-in assistant agent; an agent's process on the wrong tools; an edited instruction that a running chat ignores; a chat that shows the wrong agent; an `ON CONFLICT` on the conversations index that fails at runtime; an `assistant_runner_outdated` answer |
| [`adding-a-work-item-filter.md`](adding-a-work-item-filter.md) | Adding a filter to the work item list; a filter that a saved search or a reload drops |
| [`label-reach-and-the-duplicate-rule.md`](label-reach-and-the-duplicate-rule.md) | Changing anything that assigns, links, unlinks, deletes or moves a repository or a project; adding a label scope; an item carrying a label it can't be offered, or two labels of one name meeting; running the `TestDB_*` tests; an E2E spec that picks labels |
| [`worktree-dev-stack.md`](worktree-dev-stack.md) | Starting dev services or running migrations from a git worktree; a main checkout whose database a branch migrated |
| [`e2e-dev-server.md`](e2e-dev-server.md) | Running Playwright specs against `make dev` instead of the containerized stack; 429s or SPA-shell failures in E2E; `make test-e2e` runs that kill each other across worktrees, or an admin failure that skips the main suite |
| [`e2e-one-spec-docker.md`](e2e-one-spec-docker.md) | Proving a new SQL query or filter against the real API; running one spec in the Docker stack instead of the whole suite |
| [`checking-sql-against-postgres.md`](checking-sql-against-postgres.md) | Writing or changing a repository query; `operator does not exist` or `could not determine data type of parameter` on its first real call; a query that passes its Go test and has never met Postgres; a `TestDB_*` test that needs the built-in workflows |
| [`query-error-remount-loop.md`](query-error-remount-loop.md) | A page that spins or flickers forever on a 4xx; swapping a query's owner for a spinner while the query is in error; a bar that keeps showing stale data after a failed refetch, or stops polling on a transient error |
| [`lazy-chunk-load-failure.md`](lazy-chunk-load-failure.md) | Adding a `React.lazy` view; a white page when a chunk fails to load, or a Retry that never recovers |
| [`adding-an-enforce-test.md`](adding-an-enforce-test.md) | A rule a `CLAUDE.md` states was broken a second time |
| [`datatable-column-widths.md`](datatable-column-widths.md) | Adding a column to a `DataTable`; a Title column squeezed to a few characters at 1280px |
| [`window-fit-and-pinned-regions.md`](window-fit-and-pinned-regions.md) | Adding a page that fills the window, a pinned panel, a dock or an overlay; a short page that scrolls anyway; a wheel over a sidebar, panel or dock that moves the page; a control below a dock's edge that nothing scrolls to; a tooltip or dropdown clipped by a scrolling sidebar |
| [`url-default-filter-ready.md`](url-default-filter-ready.md) | Adding a page that starts on a default filter written to the URL; a first visit that loads everything once before the filter applies; a page that loses its default after a namespace switch or a click on its own sidebar link |
| [`unsaved-changes-guard.md`](unsaved-changes-guard.md) | Adding an editor or form page that must ask before a link, reload or tab close discards a draft; `useBlocker` throwing about a data router |
| [`board-workflow-resolution.md`](board-workflow-resolution.md) | A board card with no "Move to" targets that the item page can move; an E2E spec that maps a type to a custom workflow and can't move its item on the board |
| [`other-namespace-components.md`](other-namespace-components.md) | A component that can show an item from a namespace other than the active one (the dock's agent view, the work item graph's selection card); a pane that reads or changes the wrong namespace's item, or goes stale after a page action |
| [`graph-card-traps.md`](graph-card-traps.md) | Changing the work item graph's cards; a card that opens with Details in the old state after a toggle; focus lost when a card closes; Markdown in a card that runs past its clamp; a small card (zoomed in) whose double-click, focus, wheel or drag misses |
| [`adding-a-mirror-read.md`](adding-a-mirror-read.md) | Adding a git subcommand or option to the mirror's reader (`readAllowed`, `readRefusedOptions`); a refused option that still reaches git past `--end-of-options`; a read whose parse holds all of git's output; measuring a parse's allocations under `-race` |
| [`checking-the-serena-service.md`](checking-the-serena-service.md) | Changing `docker/Dockerfile.serena`, a Serena or language server pin, the files the supervisor writes for Serena, or an installer command; measuring the code intelligence service's memory; an instance stuck in `starting` or `error` on a real repository; a dropped language after a first start |
| [`auditing-claude-md-currency.md`](auditing-claude-md-currency.md) | After a refactor, a deletion, a long merge, or monthly: checking the docs still tell the truth; `make lint-docs` failing on `.claude/…` paths you never wrote |
| [`sigma-v4-styles-and-headless-perf.md`](sigma-v4-styles-and-headless-perf.md) | Changing the memory graph's Sigma styles or hover handling; a hover, pan or zoom that restyles every node; judging a graph speed-up from headless frame times; a relation label that never shows; a node drawn in the `@sigma/node-border` ring colour; a renderer change that paints wrong though every test passes; a merge that throws `can't be repaint`; a glyph inside a node, or a layer that stops every hover and click (`@sigma/node-image`'s picking feedback loop); a `whenState` list that never matches (it is AND); a click, double-click or hover a spec misses; a graph selection that opens the dock and moves the canvas under the pointer; tuning `NOVERLAP_MAX_ITERATIONS` or `layoutIterations` |
| [`session-written-html.md`](session-written-html.md) | Drawing HTML an agent session wrote (the brainstorm companion's mockup); adding a frame, `allow-same-origin` or a blob URL to one; relaying a loom route that an older loom lacks; a session row ended by a 404 on a relay; a page query that refetches on every agent action |
| [`agent-side-panel-tabs.md`](agent-side-panel-tabs.md) | Adding a tab to the Agents workspace's side panel (as Design and Plan were); a new tab whose reload, label or body is another tab's; an E2E spec that times out waiting for a side-panel tab at 1440 px while the header shows its button |
