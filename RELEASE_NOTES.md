# Release notes

Weaver forked from Taskwondo at `ac6bd4d` (2026-11-08); see `NOTICE.md`. The releases below are upstream Taskwondo's, kept unchanged.

# Unreleased

## New Features

- **Superpowers Workflow** — a third built-in workflow in which one agent session takes an item from design to pull request, with the statuses New, Backlog, Open, Design, Plan, Execution, Review, Done and Cancelled. Moving an item assigned to you to Design starts a loom session with the new global skill `superpowers-workflow`: the session writes a design, asks its questions in the item's agent chat and waits for your approval, then writes a plan and builds it, attaches `spec.md` and `plan.md` to the item, moves the item through Plan, Execution and Review itself, and opens a Weaver pull request in Review. Merging the pull request moves the item to Done, and ends the session when the person who merges is the item's assignee; a move to Cancelled by the assignee ends it too. No project uses the workflow until one of its item types is mapped to it in the project's workflow settings: a new project still gets Task Workflow. Two new workflow settings carry this, and any workflow can use them. **Agent sessions move items** (`agent_moves_items`) adds a Status section to a session's starting prompt, which lists the workflow's statuses and allowed moves and tells the session to move the item itself. **When a pull request merges, move the item to** (`merged_status`) moves each item linked to a merged Weaver pull request to that status when its workflow has a transition there from the item's current status, and runs that transition's actions when the person who merges is the item's assignee; an item with no such transition stays where it is, the merge still succeeds, and the pull request page says the item was not moved. Both settings are in the system and project workflow editors, in workflow API responses and requests (an absent field keeps the stored value, and `merged_status: ""` clears it), in the MCP tools `get_workflows` and `save_workflow`, and on the assistant's approval card. The merge answer gains `item_moves`.
- **GitHub CI** — the worker keeps a read-only copy of the GitHub Actions runs of every GitHub repository linked to a project, with the jobs and steps of the runs it sees running or failed and, for a failed job, the end of its log (the lines of the failed steps, at most 400 lines and 64 KiB), and never writes to GitHub. Upgrading adds the `github_ci_runs`, `github_ci_jobs` and `github_ci_syncs` tables (migration `000113`) and starts copying the runs of every project-linked GitHub repository. A project, a namespace and Global (`/d/ci`) each get a **CI** page: the latest run of each active GitHub workflow on every repository's default branch (a fork's pull request on a branch of the same name never counts), then the recent runs of every branch, filtered by repository, branch and state (kept in the URL), with a **Sync now** button and a line that says how fresh the copy is (a repository whose own copy is older says so on its row) and which repositories failed to sync. A run opens on its own page with its jobs, their steps and the failed jobs' log excerpts, or says its jobs were not copied when it only ever succeeded; everything GitHub wrote is drawn as plain text. A customer sees no CI. New endpoints: `GET /api/v1/ci-runs`, `/ci-runs/summary` and `/ci-runs/{repoId}/{runId}` and `POST /api/v1/ci-runs/sync`; the list, the summary and the sync take the same `namespace` and `project` narrowing as `GET /api/v1/items`, and one run's route takes none; existing endpoints are unchanged. The new MCP read tool `find_ci_runs` (in every set that has the read tools, and named in loom agents' prompts) lists a project's or namespace's gate and recent runs, or, given run IDs, their jobs, steps and failed logs. **Two steps are yours.** (1) For private repositories, a GitHub App needs the repository permission **Actions: Read-only**, which each installation must accept after you add it (a token needs read access to Actions); until then those repositories' CI syncs fail with `repo_actions_forbidden`, and public repositories need nothing. A job's log is downloaded only with a credential: a public repository read without one shows its runs and jobs, and says its logs need a credential. (2) **Rebuild or reinstall the `weaver-mcp` binary** wherever agents run it (the loom host's `LOOM_AGENT_MCP_COMMAND`, a Claude Code registration, the Desktop bundle) **and rebuild the assistant image**, which bundles it: `find_ci_runs` is new, and an old binary lacks it. `CI_SYNC_INTERVAL=0` turns the copy off; `CI_SYNC_INTERVAL`, `CI_SYNC_ACTIVE_INTERVAL` (for a repository with an unfinished run GitHub created or updated in the last hour) and `CI_SYNC_ANON_INTERVAL` are only the defaults, and the new **GitHub CI** card under Admin → Integrations (`GET`, `PUT` and `DELETE /api/v1/admin/settings/github_ci_sync`) overrides the switch and the three intervals without a restart; `CI_SYNC_TIMEOUT`, `CI_SYNC_POLL_INTERVAL` and `CI_SYNC_CONCURRENCY` tune the worker. The API server reads the three interval variables too, so give it and the worker the same values. Setup: `MANUAL_INSTALL.md` section 5.
- **Weaver hosts each repository's copy** — the mirror of a repository linked to a project is now a fork Weaver hosts, not a read-only copy: `git clone`, `fetch` and `push` work against `<BASE_URL>/git/<repository id>/<name>.git` with any username and a Weaver API key as the password (a push needs a write key and a role that may write to the repository, and may change branches only). Upstream's branches are kept as last fetched beside Weaver's own, a sync never overwrites or deletes a branch that holds work upstream lacks, and cleanup keeps a copy that holds such work. Repository responses carry `clone_url`, and the Repositories page shows it with a copy button. Weaver still never pushes to an upstream. New settings `MIRROR_SERVE_TIMEOUT` (default `30m`), `MIRROR_SERVE_CONCURRENCY` (`2`) and `MIRROR_PUSH_MAX_BYTES` (1 GiB). Each existing mirror converts at its next sync and refuses pushes until then. **Upgrading:** the API's `repomirrors` mount must be read-write (the repository's Compose file has it; a vendored or hand-made Compose file needs the `:ro` removed), and a reverse proxy in front of Weaver must forward `/git/<repository uuid>/` to the API unbuffered, with a request body limit at or above `MIRROR_PUSH_MAX_BYTES` and timeouts as long as `MIRROR_SERVE_TIMEOUT` (the included `nginx.conf` does)
- **Loom clones from Weaver, and a workspace moves between Weaver and GitHub** — with loom on and Weaver hosting copies (`MIRROR_DIR` set; with it unset the automatic set-up and the move onto Weaver are off, and their buttons say so), a repository you connect gets its loom workspace by itself: once Weaver's copy has synced and a project uses it, the worker asks loom to clone it from Weaver and fills in the repository's **Loom workspace**, and the repository's edit dialog shows the progress (**Cloning from Weaver…**, or the reason a set-up failed, with **Try again**). The dialog also gains a **Pushes to** line saying whether a workspace's pushes, fetches and lands go to GitHub or to Weaver's copy, with **Move onto Weaver** (GitHub stays in the checkout as the remote `github`) and **Move back to GitHub**, each asking first, and **Set up in loom** for a repository with no workspace. Only a repository connected after this release, while loom is configured, is set up by itself; existing repositories and workspaces are left as they are until someone presses a button. A set-up loom refuses or fails is retried automatically no sooner than ten minutes later, with longer waits after repeated failures; **Try again** retries at once. The Loom Agent must be a member of a project that uses the repository. This needs a loom that has the workspace routes (loom's ADEVT-1552); with an older loom the dialog says loom needs an update and nothing else changes. New endpoints under `/api/v1/namespaces/{slug}/repositories/{repoId}` for a namespace owner or admin: `GET …/loom`, `POST …/loom/setup` and `PUT …/loom/origin`; existing endpoints are unchanged. Upgrading adds the `repository_loom_setups` table (migration `000116`) and, with loom configured, the worker task `loom.workspaces`. **The name in a git URL is no longer checked:** `<BASE_URL>/git/<repository id>/<any name>.git` serves the repository whatever the name, so renaming a repository breaks no clone.
- **Agent chats on the Feed, in the dock and on the Agents pages** — a chat with one of your assistant agents (the Designer, the Planner) that waits on you now shows on the Feed under that agent's name and icon, and its link (`…/items/N?tab=assistant&agent=<key>`) opens that agent's chat in the dock, or the item's usual chat when you have none open with it. The dock marks the chat that waits in yellow, in its list and on its tab. The project and global Agents pages list your open agent chats above the loom rows, and the Agents workspace's rail lists the rows that wait on you first, loom sessions and chats alike, each with a status (Needs you, Working, Done, Idle) and, under Needs you, the chat's gist; with loom off they show for a user with the assistant, and ask loom nothing. `GET /assistant/conversations` gives each tab a new `created_at` (UTC); existing fields are unchanged and there is no migration.
- **An agent session opens its own pull request** — when an agent finishes implementing, its starting prompt now tells it to commit everything and open a Weaver pull request for its branch (and to open none when it changed no code: triage, a design or plan waiting for approval, or an answered question), with the new MCP tool `open_pull_request` (the `agent` set only): a short title and a Markdown description onto the repository's default branch. The tool returns the pull request already open unchanged, and says when the local HEAD or uncommitted files aren't in the pull request yet. The Agents workspace shows it: the session header gains a "Pull request #N" link beside "GitHub PR #N" (with "(closed)" or "(merged)" once it is), and the Changes tab gains an **Open pull request** button, which opens the dialog with the session fixed and the item's title, and becomes a link once one is open. New endpoint: `POST /api/v1/user/agent-pull-request` (an agent session's own key only; 201 when it opened one, 200 with `already_open: true` when one was already open, and `url` in both). The item agent-session JSON gains `pull_request` (`repository_id`, `repository_name`, `number`, `state`, `title`, or null); existing fields and endpoints are unchanged. No migration. Sessions already running keep their old prompt. **Rebuild the `weaver-mcp` binary on the loom host** for the agents to have the tool.
- **Agents workspace: uncommitted changes and push status** — with a loom that reads a session's worktree against its head, the Changes tab shows only what the agent hasn't committed, on the commit it sits on ("uncommitted on abc1234", or "Nothing uncommitted on abc1234."), and reads itself again when the agent commits. With a loom that pushes on commit, the Push button gives way to a status line that says whether loom has pushed the branch ("Pushed abc1234 2 minutes ago.", "Commits not pushed yet.", "Push failed: …" in loom's words, or "Automatic push is off for this workspace."), with **Push now**, which pushes the branch as it is, without committing, at once, mid-turn too. Land then shows whenever the branch has commits ahead of its base, and its dialog names the commit that lands; while the agent has uncommitted files Land waits, and says so, because loom won't land over them. Viewers see the status line but not Push now or Land. A closed session's "Pushed to origin at …" line also covers loom's own pushes: the agent session JSON's `pushed` (same shape) is now the later of Weaver's Push and the push loom reports, which Weaver keeps on the session row. An older loom keeps the full diff since the base and the Push button. `GET /api/v1/{namespace}/projects/{key}/items/{n}/agent-session/diff` takes `against=base|head`, relayed to loom; any other value gets 400 `agent_diff_against_invalid`, translated in all nine languages. A request without it is unchanged.
- **Assistant agents read and attach files** — the new `author` tool set, which the Designer and the Planner run on, is the reader's tools plus `add_comments` and two new MCP tools that carry a file's content in the call (the `author` set only): `add_attachments` uploads files to work items (`content` for text, `content_base64` for any other file, at most 1 MiB each), and `read_attachments` reads an item's text attachments in pages, with line numbers (a file over 1 MiB, or one that isn't text, is described instead). **Upgrading:** rebuild the assistant image and update the host's `weaver-mcp` binary before an agent runs on the `author` set; an older runner refuses it.
- **Screens beside an assistant chat** — an assistant agent whose tool set includes the new MCP tool `show_screen` (the Designer and Planner's `author` set; the built-in Assistant doesn't have it) can show a page of HTML, such as a mockup or a choice between layouts, in a panel beside its chat. The panel opens over the item page from the sidebar to the dock, has previous and next, **Widen** and **Show page**, and the dock gains a **Screen N** button to bring it back (below the large breakpoint the dock switches between **Chat** and **Screen N**). A click on a choice in the page is a pick: it shows as a chip above the message box and rides with your next message, which may have no text of its own, and stays on that message in the transcript. A screen is drawn in a sandboxed frame that can't reach Weaver, your login or the network. Each chat keeps up to 100 screens of up to 256 KiB until **New chat**. The tool asks for no approval, since it changes no Weaver data. New endpoints under `/api/v1/assistant` (system admins only): `POST /screens` (an agent's chat key only), `GET /conversations/{id}/screens` and `GET /conversations/{id}/screens/{screenId}`; `POST /conversations/{id}/messages` gains an optional `picks` list and accepts empty `text` when there are picks, and `GET /assistant/agents` gains `screens`; existing fields and endpoints are unchanged. **Upgrading adds migration `000106_create_assistant_screens`. Rebuild the assistant image** so the runner's tool set and the MCP server have `show_screen`.
- **A move can run any assistant agent** — a transition action of the new type `run_agent` runs an assistant agent unattended when an item is moved across its transition: with a shared skill, a prompt or both, in the mover's chat with that agent on the item, so the transcript is kept. Each agent has an unattended rule: `off` (no action may name it, and a run already queued for it fails when it starts), `read_only` (the run's reads go ahead and every call that would ask is refused) and `standard` (the changes the Assistant's runs already made: priority, labels, new comments and the like, never status, assignee or due date). A new agent starts at `off`; the Assistant is `standard`. A run is judged by the rule its agent had when it started, and a run waits only for another run by the same mover of the same agent on the item: runs of two agents, or of two movers, on one item don't wait for each other. A custom agent that an action names can't be deleted or turned `off` until the action is changed or deleted. **`run_assistant_skill` still works** and is saved as `run_agent` naming the Assistant, with a warning in the log; reads always say `run_agent`, and a request that sends `run_assistant_skill` together with `agent`, or that changes a `run_agent` action naming another agent to `run_assistant_skill`, is refused with 400 (`transition_action_type_deprecated_conflict`). Actions gain `agent` (the agent's key), and a run may have no skill; the MCP tools `get_workflows` and `save_transition_actions` carry it. **Upgrading adds migration `000104`**, which turns every stored `run_assistant_skill` action into a `run_agent` action naming the Assistant. Existing runs keep their history as the Assistant's.
- **Item checks** — Weaver can check each open work item against the five items nearest to it by the semantic search embeddings, in one call to a language model, and flag an item that repeats another (`duplicate`), overlaps one (`overlap`), contradicts one (`conflict`), has been overtaken by one (`stale`) or is contradicted by its own comments (`self_stale`), each with a confidence of high or medium. The findings are suggestions: nothing changes an item. They show on the item page under **Possible problems**, where a project owner, admin or member can dismiss and restore each one; as a **Possible problems** filter on the item lists and graphs (kept by saved searches and carried across a project and global scope switch) and a mark on rows in the item lists; in the MCP tools (`get_items` has a `problems` section, on by default and fetched only for an item that has open findings, and `find_items` takes `has_problems`); and in the starting prompt of an agent session, which lists at most five. **Off by default.** An admin turns it on under System Settings → Features → Item checks, which needs semantic search on and a model provider key saved under System Settings → Integrations → Model provider (Anthropic, `claude-haiku-5-5` by default, with an optional base URL for a gateway). **Turning it on sends the title, description and comments, internal ones included, of every open item and its nearest items in every project to the model provider; attachments are never sent**, and a check costs about $0.0025 on the default model, so checking 500 open items once is about $1.25. New endpoints: `GET /api/v1/{namespace}/projects/{key}/items/{n}/findings` (`include_dismissed=true` adds dismissed ones), `POST …/findings/{findingId}/dismiss` and `…/restore`, `GET /api/v1/admin/item-checks` and `POST /api/v1/admin/item-checks/recheck`, and `GET`, `PUT` and `DELETE /api/v1/admin/settings/model_provider`; work item responses gain `open_findings_count`, and the project and global item list endpoints take `has_problems=true`. Existing endpoints are unchanged. **Upgrading adds the `item_check_queue` and `item_findings` tables (migration `000099_item_checks`)**; the worker does the checking, so it must be running, and `ITEM_CHECK_INTERVAL` (default `30s`) and `ITEM_CHECK_DELAY` (default `2m`) tune it. Setup: `MANUAL_INSTALL.md` section 13
- **Compare two revisions of a mirrored repository** — `GET /api/v1/repositories/{repoId}/compare?base=&head=` answers two revisions' merge base, the commits `head` adds (newest first, at most 250) and the diff from the merge base to `head`, to anyone who can read the repository. The diff comes file by file, in the shape the Agents workspace's Changes view draws, within limits: 1 MiB of lines, 5,000 lines a file, 2,000 bytes a line and 3,000 files. A file whose hunks were left out still has exact counts and says why. `base` and `head` each take a branch or tag name or a full commit hash, so a branch merged with a merge commit or a fast-forward still compares by its commits after it is deleted. Two revisions with no common history get 409 `no_merge_base`, translated in all nine languages. It is groundwork for pull requests, and nothing in the UI uses it yet. Existing endpoints are unchanged.
- **"via Assistant" on what the assistant writes** — a comment the AI assistant posts, and a change it makes to an item, now show "via Assistant" beside your name on the item page (comment headers, inline comment threads and the Activity timeline), and the MCP tool `get_items` prints the same mark on comment and history lines, so a hand-off written by an unattended run can be told from what you typed. The assistant still acts as you, with your permissions. Weaver sets the mark from the key the assistant's chat holds, never from anything a request sends, and nothing written with your own key, in the browser or before upgrading is marked. Customer portal responses never show it. Comment responses gain `via_agent` (`key` and `name`), and events written by the assistant carry `via_agent_key` and `via_agent_name` in their `metadata`; existing fields are unchanged. **Upgrading adds migration `000102`.** **Rebuild the `weaver-mcp` binary on the loom host** for `get_items` to print the mark.
- **Merged state on the Graph** — the worker finds when an agent session's branch is merged to the repository's default branch (from the mirror: a `Merge branch '<branch>'` commit after the session began), and the Graph's amber "ready to close" halo also marks an open item whose latest session's branch is merged, whose session has ended or whose agent reports done, with no unfinished sub-items. The tooltip and cards name the rule and show the branch with "Merged <date>" or "Not merged yet". Sessions that ended before upgrading, and installs without the mirror, show neither. The session JSON gains `branch`, `merged_at` and `merge_commit`, and `GET /api/v1/agent-sessions` gains `include_ended=true` (each item's latest session, ended ones too); existing fields and the default answer are unchanged. **Upgrading adds migration `000101`.** It needs loom and `MIRROR_DIR`; `LOOM_MERGE_INTERVAL` (default `5m`) sets how often it looks.
- **The assistant creates, edits and deletes workflows** — the AI assistant can now create a system workflow (name, description, statuses, transitions), change one (rename it, add, change or remove statuses and transitions) and delete one, through the new MCP tool `save_workflow` and `delete` with kind `workflow`. Every call asks for approval first: the card lists the statuses and transitions the call adds, changes or removes, and a change that would delete the actions on a transition names those transitions in red; a call that drops actions asks again even after "Approve for this chat". Weaver checks the named list before saving and refuses a change that would delete actions it doesn't name. Only system admins can use the tool, and project workflows are refused. **Rebuild the assistant image and the `weaver-mcp` binary on the loom host** to get it; the MCP server now has 27 tools. The workflow `PATCH` (`/api/v1/admin/workflows/{id}`) now also refuses an invalid status category and a first status that is not a to-do one, as the create route already did, so an API client that relied on saving either gets a 400; other endpoints are unchanged.
- **The assistant manages labels** — the AI assistant and the MCP server can create, edit and delete labels at the global, namespace, project and repository scopes, with the new tool `save_labels` (a list of entries: one without `label` creates a label from its name, colour and description; one with `label` edits only the fields it gives) and a new `label` kind on `delete`. Global labels need a system admin; the other scopes need the same roles as the UI (an owner or admin of the namespace for namespace and repository labels, of the project for project labels). Every change shows an approval card first, and a label delete asks every time, even after "approve for this chat". Deleting a label removes it from every item that carries it, as the UI does, and the reply says how many items lost it. Loom agent sessions get neither change, and transition-action runs never use `save_labels`. No API change.
- **Server activity log** — Weaver now stores one entry for every API call and for everything it does on its own (transition actions, agent session steps, assistant runs, worker tasks), with its caller, namespace, item, outcome and duration, so "what happened to this item?" can be answered without `docker logs`. System admins read all of it under System Settings → Logs, with filters kept in the URL, a detail panel, an auto-refresh switch and a retention card; namespace owners and admins read their own namespace's entries under Namespace Settings → Logs, and never another namespace's or one that belongs to none. It is a diagnostic log, not an audit trail: it can lose entries when the server is under pressure (a counter, `weaver_server_log_dropped_total`, counts them), and a request or task never waits for it. Entries never hold request or response bodies, headers other than `User-Agent`, query strings, credentials, prompts or an error's message. By default the log keeps 30 days and 1024 MB, the oldest entries going first; an administrator can change both in the retention card without a restart, and `SERVER_LOG_MAX_AGE_DAYS`, `SERVER_LOG_MAX_SIZE_MB` and `SERVER_LOG_QUEUE_MAX_MB` (the cap on the NATS stream entries wait in, default 256) set the defaults. New endpoints: `GET /api/v1/admin/logs`, `/admin/logs/{logId}` and `/admin/logs/stats`, `GET /api/v1/namespaces/{slug}/logs` and `/logs/{logId}`, and `GET`, `PUT` and `DELETE /api/v1/admin/settings/server_log_retention`; existing endpoints are unchanged. **Upgrading adds the `server_logs` table (migration `000100`) and, on first use, the NATS stream `WEAVER_LOGS`**; with `NATS_URL` set the worker must be running for entries to reach the table, and without it the API server writes them directly. Setup: `MANUAL_INSTALL.md` section 5
- **Library docs for the assistant** — a **Look up library docs (Context7)** switch on the AI assistant card (System Settings → Features) lets new chats look up current third-party library and tool docs on [Context7](https://context7.com), so the assistant can check what it says about an outside tool instead of answering from memory. It is off by default. Lookups run without an approval card and send the assistant's search text to Context7, an outside service; the prompt tells the assistant never to put anything it read in Weaver into a lookup. Set `ASSISTANT_CONTEXT7_API_KEY` on the assistant container to raise Context7's rate limit; without it lookups use the anonymous limit. Saving the switch stops running chats, which pick up on their next message. The new system setting is `assistant_context7` (a boolean), and the assistant status gains `context7_setting` and `context7_key_set`; existing fields are unchanged.
- **GitHub issue copy** — the worker keeps a read-only copy of the issues and comments of every GitHub repository linked to a project. Upgrading starts copying the issues of every project-linked GitHub repository; pull requests are skipped, and nothing is ever written to GitHub. For private repositories, a GitHub App needs the repository permission **Issues: Read-only**, which each installation must accept after you add it (a repository token with access to issues works without it). The copy is read-only: four endpoints under `/api/v1/{namespace}/projects/{projectKey}/issues` serve it (the list, `/summary`, `/filters`, which lists the labels and assignees the filters offer, and `/{repoId}/{number}`), and `POST /sync` only asks the worker for a fresh sync. Set `ISSUE_SYNC_INTERVAL=0` to turn it off; `ISSUE_SYNC_ANON_INTERVAL`, `ISSUE_SYNC_TIMEOUT`, `ISSUE_SYNC_POLL_INTERVAL` and `ISSUE_SYNC_CONCURRENCY` tune it. Each project gets an **Issues** page, which lists the copied issues, filters them by state, repository, label and assignee, searches them, and has a **Sync now** button. It shows how fresh the copy is and which repositories failed to sync, and updates itself while a sync runs. An issue opens on its own page with its thread; third-party text is rendered safely (no raw HTML, and no request made with your login). System Settings → Integrations now notes that the GitHub App needs the **Issues: Read-only** permission.
- **GitHub issue sync settings** — administrators can turn the GitHub issue sync on and off and set its two intervals (for repositories read with a token or the GitHub App, and for public repositories read anonymously) in the new **GitHub issues** card under Admin → Integrations, and a change applies without a restart. `ISSUE_SYNC_INTERVAL` and `ISSUE_SYNC_ANON_INTERVAL` are now only the defaults, used until an administrator saves settings. The API server now reads both variables too, for the card's defaults and the Issues page's "sync is off" line, so a deployment that sets them must give the API server and the worker the same values; otherwise the card shows the built-in defaults while the worker follows its own, and saving the card applies what the card showed. While sync is off a project's Issues page says so and its **Sync now** button is disabled; the copied issues stay readable. The issues summary endpoint gains `sync_enabled`, and `GET`, `PUT` and `DELETE /api/v1/admin/settings/github_issue_sync` read, save and reset the settings; existing fields and endpoints are unchanged.
- **Global view across namespaces** — `/d` now shows everything you can reach in every namespace: work items (list, or a board with To do / In progress / Done / Cancelled columns), milestones, repositories, agent sessions, and projects grouped by namespace, each row labelled with its namespace. Projects where you are only a customer never appear. The same pages exist per namespace (`/<namespace>/items`, `/milestones`, `/repositories`, `/agents`), and the global pages have a namespace filter. The default namespace's own project URLs (`/d/projects/KEY/...`) are unchanged
- **Global list endpoints** — `GET /api/v1/items`, `/milestones`, `/repositories` and `/agent-sessions` take optional `namespace=a,b` and `project=<namespace>/<KEY>` filters; `/items` also takes `status_category` (`todo`, `in_progress`, `done`, `cancelled`) and rejects `status` and a display-ID `parent`. Existing endpoints are unchanged
- **MCP `find_items` without a project** — omit `project` to list across every project you can reach (pass `namespace` to narrow it), filtered with the `status_category` argument; a key that exists in two namespaces is printed as `namespace/KEY-N`
- **"New item" picker groups projects by namespace** — the project picker in the create dialog groups projects under their namespace and selects by project, so two namespaces with the same project key are distinguishable
- **Source repositories** — namespaces register source repositories in a catalog (Namespace Settings → Repositories; System Settings → Repositories for the default namespace). GitHub repositories get their metadata (description, default branch, visibility, stars, archived) synced by the worker, with an optional per-repository access token stored encrypted; other hosts are stored without metadata
- **Project repositories** — project owners and admins choose which catalog repositories their project uses (Project Settings → Repositories)
- **Work item links** — link a work item to 0..* of its project's repositories from the item's Repositories tab, the create form or the MCP tools (`get_projects` lists a project's repositories; `create_items` and `update_items` link and unlink them by name); links appear in the Activity log
- **Repository filter** — filter the work item list by repository (including "No repository"); saved searches keep the filter
- **`REPO_SYNC_INTERVAL`** — how often the worker re-syncs stale repositories (default `1h`)
- **Repository mirrors** — the worker keeps a git mirror of every repository linked to a project (since replaced by a copy Weaver hosts, which takes pushes: see "Weaver hosts each repository's copy" above), in sync with upstream branches and tags (every `MIRROR_SYNC_INTERVAL`, default `15m`, or on **Sync**), and repository rows show the mirror's status, last sync and error. Weaver never pushes to an upstream. **Upgrading starts mirroring every project-linked repository** into the new `repomirrors` volume; set `MIRROR_DIR=` (empty) in `.env` to opt out. Generic (non-GitHub) repositories are mirrored too, and their **Sync** button now queues a mirror sync

- **Assistant and API read access to mirrored code** — `GET /api/v1/repositories/{repoId}/branches`, `/tree`, `/file` and `/search` read a repository's mirror for anyone who can see the repository (system admins, namespace members, and non-customer members of a project it is assigned to), and the MCP server gains matching read-only tools (`read_code`, `search_code`). `/search` takes `context=0..5`, which adds the lines around each match (`context_before`, `context_after`); without it the response is unchanged. **`repositories` is now a reserved namespace slug**, because the new routes start with it: creating or renaming a namespace to that slug is refused

- **Symbol queries on mirrored code** — `GET /api/v1/repositories/{repoId}/symbols?path=` lists the symbols of a file (with their members), `/symbols/find?name=&path=&body=&substring=` finds symbols by name (optionally with their source), and `/symbols/references?name=&path=` lists where a symbol is used, each with the lines around the use. They answer for anyone who can read the repository, from its default branch at the mirror's head, once a system administrator has turned **Code intelligence** on for it and the `serena` service is running; the answer carries the `commit` it was read at. Each call is limited to 10 seconds: the first query on a repository after the service starts or its code changes can take minutes, and answers 503 `code_intelligence_warming` (with `Retry-After: 30`) while Serena finishes, so retry or use `/search`. Answers are capped (1,000 symbols in an overview, 100 in a search with 256 KiB of source, 200 references) and say `truncated` when something was left out. 13 new error keys (`code_intelligence_*`, `symbol_*`, `path_not_a_file`, `invalid_symbol_name`) are translated in all nine languages.

- **Symbol tools in the MCP server** — three read-only tools put the symbol routes in an agent's hands: `get_symbols` outlines files of one repository (`repository`, `paths`), `find_symbols` finds where symbols are defined (`names`, with `repositories` or a `project`, and optionally `path`, `body` for each symbol's source and `substring`), and `find_references` lists every use of symbols of one repository (`repository`, `symbols` as name and defining file). A call takes at most 20 files, symbols, or (for `find_symbols`) name and repository pairs. They answer from the default branch, at the commit each answer prints, for repositories whose **Code intelligence** switch is on; with a `project`, `find_symbols` lists the repositories whose switch is off in one line and asks only the others, while a repository named in `repositories` is asked and the API's refusal is printed under it; a refusal that is not about one target (off, not ready, still warming) stops that repository and the result says which targets went unanswered. The assistant runs them without an approval card, and its prompt prefers them to `search_code` for a symbol or a file. The agent prompt gains a "Finding code" section, for sessions whose repository or linked repositories have code intelligence on, that names the repositories and says to use the tools before grep. The MCP server now has 25 tools; no existing tool changed. **Loom agent sessions get the tools only from a rebuilt `weaver-mcp` binary on the loom host**; until it is rebuilt, new sessions run without them.

- **Memory search** — `GET /api/v1/memories/search` and the MCP tool `find_memories` search every stored version of the memories of the repositories the caller can read, returning one hit per file marked current, superseded or deleted. Only the first 100,000 characters of a file are indexed, so text past that is not found

- **Repository code viewer** — each repository on a project's Repositories page now opens on its own page. The page browses the mirror's files in a folder tree, highlights code, links to individual lines, renders READMEs and markdown, and switches between branches and tags. The branches endpoint (`GET /api/v1/repositories/{repoId}/branches`) also returns `tags` and `truncated`

- **Memory facts (optional)** — a new `graphiti` Compose profile (services `graphiti` and `falkordb`, plus the embedder `ollama`) extracts the facts each repository's memory files state. A repository's memories page then shows them beside each file, flags a file that a newer one contradicts, ranks the generated `MEMORY.md` so rules come first and contradicted files sink, and offers curation proposals (edits that fix contradictions and duplicates) for a person to accept or reject; an accepted edit is stored as a `curation` version. System admins can rebuild a repository's facts. Off unless `GRAPHITI_URL` and `GRAPHITI_TOKEN` are both set. **With the default provider, memory file content is sent to the Anthropic API** (`LLM_API_KEY`); `LLM_PROVIDER=openai` with local Ollama keeps it on your machine. `GET /api/v1/repositories/{repoId}/memories` gains `facts`, `index_source`, `invalid_facts` on each file, and a top-level `open_proposals`; existing fields are unchanged. The `ollama` and `ollama-init` services now also start under the `graphiti` profile, and a `graphiti` image is published beside the others. Setup: `MANUAL_INSTALL.md` section 11

- **Memory fact search** — `find_memories` and `GET /api/v1/memories/search` also search the facts that memory files state, not only the files: each fact comes back with whether it is still valid, what replaced it or contradicted it, and the file versions that state it, ranked by meaning and keywords together. A search scoped to a repository that is still extracting facts says so and returns file matches only. Needs the `graphiti` Compose profile; searching by meaning uses Ollama (`OLLAMA_URL` on the API and the worker) and falls back to keywords without it. `GET /api/v1/memories/search` gains a `facts` section; existing fields are unchanged, and with the profile off the output is as before. Setup: `MANUAL_INSTALL.md` section 11

- **Memory graph view** — a repository's memories page gains a **Graph** view (with the `graphiti` profile on) that draws the entities and facts extracted from its memory files, with Sigma.js and Graphology, and its layout computed in a Web Worker so a large graph doesn't block the page. The graph is tidy and coloured by cluster, with small groups set aside to one side, arrows on links, and names on a backing that grow with an entity's facts. It can be filtered by file, can hide invalidated facts or show older ones, and opens a fact's source version from its details. Hovering or selecting an entity highlights it, its facts and its neighbours and dims the rest, and relation labels show on hover and when zoomed in, on links long enough to carry them. A **Find entity** field selects an entity by name and centres the graph on it. The file filter, **Show invalidated** and **Show older facts** hide nodes and links in place instead of laying the graph out again. New endpoint `GET /api/v1/repositories/{repoId}/memories/graph`; existing endpoints are unchanged.

- **Labels are records at four scopes** — a label has a name, a colour and an optional description, and is defined once as a global, namespace, project or repository label. Renaming or recolouring it changes every item that carries it. An item offers and shows only the labels that reach it: global ones, its namespace's, its project's, and those of every repository linked to it. A name can't be taken twice where two labels would reach the same item (two repositories may share one), and a clash says which label is in the way. Owners and admins of a level manage its labels (System Settings for global, the Labels tab of Namespace Settings for namespace and repository labels, the Labels tab of Project Settings); anyone who can edit an item applies them. Existing labels became project labels, still attached to their items.
- **Label picker and chips** — a searchable, keyboard-driven picker replaces the comma-separated label inputs in the item sidebar and the create form, and every label is drawn as the same tinted chip in the list, board cards, item sidebar, timeline and milestone dashboard. A repository label always shows its repository (`weaver · api`). Project owners and admins can create a project label from the picker.
- **Label filter and bulk labeling** — a Labels filter on the project list and board includes, excludes, and matches all or any of the chosen labels; saved searches keep it. The bulk toolbar on the project list and queue list adds or removes a label on every selected item.
- **`labeled` and `unlabeled` timeline entries** — each label added to or removed from an item is its own Activity entry. Unassigning a repository from a project, or unlinking it from an item, takes its labels off the items that no longer reach them, with an entry for each.
- **Labels in the MCP tools** — labels are set through `update_items` (`labels` replaces them; `add_labels` and `remove_labels` now change them in one request per item) and `create_items`, filtered with `find_items` (`label`, items carrying all of them), and listed with `get_projects` (`include: ["labels"]`, with each label's scope and description). Names match without case, and a repository's label is written `<repository>/<label>`. Agent sessions are told an item's labels and their descriptions.
- **Code intelligence service (optional)** — a new `serena` Compose profile runs [Serena](https://github.com/oraios/serena) language servers over a checkout of the default branch of each mirrored repository whose new **Code intelligence** switch is on, so symbol lookups cost memory once per repository however many sessions ask. System administrators turn the switch on in a repository's edit form (it appears once `SERENA_URL` and `SERENA_TOKEN` are set), and a **Code intelligence** badge marks the repository for everyone who sees it. The service serves Go, TypeScript and Python, keeps each checkout at its mirror's head, installs the repository's dependencies without running install scripts, build backends or editable installs, and exposes three read-only tools (`get_symbols_overview`, `find_symbol`, `find_referencing_symbols`) behind a bearer token on the `serena` network, which only the API joins besides it. The API answers symbol queries from it (see "Symbol queries on mirrored code"); the MCP server and the assistant do not use it yet. **Turning the switch on makes the service download that repository's dependencies from the internet and run language servers over its code: turn it on only for repositories you trust.** The profile is off by default and `SERENA_MEMORY_LIMIT` caps its container. The switched-on repositories share one container and are not isolated from each other: a repository's build configuration can make its language server read another switched-on repository's checkout, so switch on only repositories whose committers may read all the others (`MANUAL_INSTALL.md` section 12 has the detail). An install that runs its own copy of the Compose file must add the `serena` service (with `init: true`), the `serena` network and the `serena_data` volume by hand. A dev stack that publishes Postgres, NATS, MinIO or graphiti on the host is reachable from the service: switch repositories on only where those ports are not published. Setup: `MANUAL_INSTALL.md` section 12
- **Agent environment variables** — agent sessions can be given named variables, such as API keys, written into a `.env` file in their worktree.
  - **Storage and management.** Namespace owners and admins, and project owners and admins, store variables, each secret or plain, for their namespace, their project or one of its repositories: the **Agent environment** tab of Namespace Settings and of Project Settings, and System Settings → Agent environment for the default namespace and its repositories, shown while loom is on. Values are encrypted with the instance key; a secret's value is never shown again after it is saved and can only be replaced. A repository's settings tick the names its agents get by default. Limits: 100 variables per owner, 300 default names per repository, 300 picks per start, names of at most 128 bytes and values of at most 8,192 bytes without control characters.
  - **The Start dialog.** The Start agent dialog gains an **Environment** checklist of every variable in reach, with the repository's defaults ticked. A session gets only the names picked for it, and where a name is defined twice the repository's value wins, then the project's, then the namespace's. The agent itself can't choose: a start by the agent bot gets the repository's defaults.
  - **The writer and `write_env_file`.** At startup, and again through the new `write_env_file` tool, the session's `weaver-mcp` writes the picked variables as one delimited block in `.env` at the root of the worktree, keeping the rest of the file. It refuses to write a `.env` the repository tracks, and adds `/.env` and its temporary file's name to the repository's git exclude when git doesn't already ignore them. Only a server with `WEAVER_ENV_FILE` set writes, so a person's own Claude session is untouched.
  - **The API.** New routes: `GET`, `POST`, `PATCH …/{name}` and `DELETE …/{name}` on `…/agent-env` under a namespace (`/api/v1/namespaces/{slug}`), a project and a repository; `GET` and `PUT …/agent-env-defaults` under a repository; and `GET /api/v1/user/agent-env`, which answers only to a live session's own key. The launch options gain an `env` field, and a start takes an optional `env` list of names; without it the session gets the repository's defaults. Existing fields are unchanged.
  - **Redeploy `weaver-mcp` on the loom host.** An old binary writes no `.env` and has no `write_env_file` tool at all.

## Improvements

- **Sync intervals in decimal minutes** — the GitHub issues card and the GitHub CI card's anonymous interval show an interval that is not whole minutes as decimal minutes (90 seconds is 1.5), accept up to two decimals with a dot or a comma (`1.5` or `1,5`), and keep the stored seconds when you save without touching the field, so the issue card no longer turns 90 seconds into 120.
- **Clearer sync cards** — the "saved" notice on both sync cards goes away after 3 seconds, and "Use the defaults" on the GitHub CI card asks before it discards unsaved edits. The GitHub App note under Admin → Integrations names **Actions: Read-only** for CI runs.
- **The CI run page stays current** — a run page leaves out an empty Branch row and refreshes when its repository's CI changes, so a settled run that is re-run on GitHub updates without a reload.
- **Merge notices use display names** — a pull request's merge notices name a custom status by its display name, and the workflow editor shows a stored merged status that the workflow lacks as "X (unknown status)". The merge answer's `item_moves` entries gain `status_name`, the status's display name in the item's workflow (its own name when it has no display name, left out when unknown).
- **The search hint only where it works** — the "(/)" hint in the search fields shows only on a device with a mouse and keyboard.
- **MCP** — the `save_workflow` description says again that it needs a system admin. `find_ci_runs` says that CI sync is off on every page of a listing, names the arguments that conflict in the order of its schema, and, when its output must shrink to fit, keeps a log excerpt at 200 bytes where halving it would cross that minimum. An agent's starting prompt writes a status as `Display (key)` when two statuses share a display name, and lists the item's current status's moves first, before the list is capped.
- **CI log excerpts are cleaner** — an excerpt drops terminal OSC sequences and control characters (C0 and C1, tab kept), and a progress-bar line keeps only its last redraw.

## Bug Fixes

- **A copy that failed no longer shows a tick** — copying a clone URL shows one tick and announces "Copied" only when the copy worked, and a failed copy shows no tick on any copy button (API keys pages, file view, item page).
- **A chat-only item's description opens again** — in the Agents workspace, switching to another chat-only item and back opens its description.
- **A merge whose last read fails still answers** — when the merge and its item moves happened but the final read of the pull request failed, the call answers success with the pull request marked merged (with `merged_at` set) and its `item_moves`, where it used to answer an error for a merge that had landed.
- **`POST /api/v1/ci-runs/sync` while CI sync is off** — it answers `queued: 0` and queues nothing.
- **The board shows every item** — a project's board and a queue's board build their columns from the project's default workflow, and an item whose type is mapped to another workflow could hold a status with no column there (a task in Plan on a project whose default is Task Workflow): the board left it out, with no sign that it had. The board now adds a column for each such status its items hold, beside the other columns of its category. The moves a card offers still come from the default workflow, so a card in an added column offers none; move it from the item page.

## Breaking Changes

- **Complexity is a level, not a number** — an item's `complexity` is now `low`, `medium`, `high` or `xhigh` (or unset), the same scale in every project, and the project setting `allowed_complexity_values` is gone. In the API, a create or update that sends a number for `complexity` is a 400 that names the four levels, a project update that carries `allowed_complexity_values` at all is a 400 that says it was removed, and `null` still clears the field. What breaks:
  - **Existing numbers are cleared.** No number maps onto a level, so the upgrade sets every item's complexity to unset and records one system event on each item that had one, shown in its activity as "System cleared Complexity" with the old number, so you can see what to re-set. Upgrading adds migrations `000109_drop_allowed_complexity_values` and `000110_complexity_levels`. To list those items before you upgrade: `SELECT p.key || '-' || wi.item_number, wi.complexity FROM work_items wi JOIN projects p ON p.id = wi.project_id WHERE wi.complexity IS NOT NULL`.
  - **Rebuild the MCP server with the API.** An older `weaver-mcp` cannot decode an item that carries a level, so its `get_items` and `find_items` fail on that item once someone sets one. Upgrade the API first, then update the loom host's `weaver-mcp`, rebuild the assistant image and rebuild the Claude Desktop MCPB bundles. A new MCP server cannot decode an old API's numeric complexity either, so pointing a new `weaver-mcp` at an old Weaver fails `get_items` and `find_items` on any rated item.
  - **Scripts and open pages.** A script that sends or reads a number needs the levels instead, and a web page opened before the upgrade sends numbers (400) until it reloads, so reload open pages after the upgrade. An old page still open on Project settings → Work Items blanks the app until it is reloaded.
- **The MCP server's 76 tools are replaced by 22** — every old tool name is gone, with no aliases, so a script, a prompt or a saved instruction that names one (`get_work_item`, `list_work_items`, `update_work_item`, `add_comment`, `set_namespace`, …) must move to the new set. The HTTP API is unchanged. What changes for a client:
  - **Tools take lists.** `get_items` returns whole items (fields, comments, relations, sub-items, repositories) for many references in one call; `update_items`, `create_items`, `add_comments`, `relate_items` and `log_time` change many things in one call (up to 200) and report one line per target. `find_items` lists by filter, searches by keyword and reads the inbox; `get_projects` returns a project's statuses, milestones, repositories, members and queues; `read_code` reads several files or directories and `search_code` runs several searches, each match with its surrounding lines; `find_memories` returns the matching memory files in full; `update_project` and `save_transition_actions` cover project and workflow administration.
  - **References are names.** Items are `KEY-N` or `namespace/KEY-N`, users an email or `me`, milestones, queues and repositories their names; no tool asks for a UUID that another call has to fetch first. `set_namespace` is gone with the session state behind it: a bare key resolves when one namespace has it, `WEAVER_NAMESPACE` breaks a tie, and an ambiguous reference fails with the qualified candidates.
  - **One `delete` tool** removes items, comments, attachments, time entries, milestones, queues, projects and transition actions, one kind per call. The assistant asks about every `delete`, even after "approve for this chat".
  - **Results are bounded.** A result stays under 40,000 characters and ends with what was left out and the call that returns it.
  - **`WEAVER_TOOLSET`** (`full` by default, `assistant`, `agent`) picks the tools a server registers, replacing `WEAVER_ASSISTANT`. Loom agent sessions get no `delete`, `update_project` or workflow tools.
  - **Upgrading:** update the `weaver-mcp` binary wherever it runs outside the images (the loom host's, a Claude Code registration, the Desktop bundle) together with the images: agent prompts name the new tools. Existing assistant chats keep their transcripts and start a new Claude session on their next message, so the assistant no longer remembers the earlier turns. The seeded `/agentic-workflow` skill is rewritten to the new tools unless it was edited.
  - The tool definitions a session loads shrink from about 48 KB to under 24 KB.

## API and upgrade notes

- **Superpowers Workflow on upgrade** — upgrading adds the columns `agent_moves_items` and `merged_status` to `workflows` (migration `000114`) and seeds the global skill `superpowers-workflow` (migration `000115`, skipped when a live global skill of that name exists); the API then seeds the built-in Superpowers Workflow with its transition actions at its first start, unless a system workflow of that name exists. Renaming the built-in makes the next start seed a fresh one, as with Task Workflow and Ticket Workflow. Built-in workflows list by name, so wherever Weaver picks a built-in workflow itself it now prefers Task Workflow by name, then a built-in whose sessions do not move items, not the first in the list. That covers four places: the default workflow of a new project that names none; the system's default mapping of item types to workflows, written at the first start; the same mapping built for a project when that setting is missing; and the web app's fallback for a project with no default. An older version run against the upgraded database picks Superpowers Workflow there. A built-in workflow cannot be deleted, so before rolling back, rename it to a name that sorts after "Ticket Workflow".
- `labels` in an item request now accepts label names or ids and rejects a name that is not a label (`label_not_found`); it no longer creates labels. A name two labels of the item's reach share is `label_ambiguous`: send the id. Responses keep `labels` as a list of names, with repository labels as `<repository>/<name>`, and add `label_details`.
- `?label=` on the item list is deprecated in favour of `labels_all` (the new `labels_any` and `labels_none` complement it): it still works and logs a warning, and sending both is a 400.
- Creating a label requires a colour (`#rrggbb`).
- Splitting an item gives each part the original's labels, except the repository labels of repositories that part is not linked to.
- A saved search or saved view that names a deleted label drops it on load, and a URL that names one shows an "Unknown label" chip on the project list and board (the global Items page counts it in its filter without a chip).
- A namespace whose slug is `labels` is shadowed by the new `/labels` routes.
- `ci-runs` is a reserved namespace slug: a new namespace, or a rename, cannot take it. A namespace already named `ci-runs` is not changed, but the new `/api/v1/ci-runs` routes overlap its own: `GET /api/v1/ci-runs/projects/{key}` reaches the CI handler instead of the project. Rename such a namespace before upgrading.
- Moving a project to another namespace now fails with `project_label_clash` when one of the project's labels has the name of a label of the target namespace, and assigning a repository to a project fails with `repo_label_clash` when one of its labels has the name of one of the project's own.
- `PATCH /api/v1/namespaces/{slug}/repositories/{repoId}` accepts a boolean `code_intelligence`, which only a system administrator may send (403 `code_intelligence_admin_only` otherwise, with nothing else in the request changed); every source repository response gains `code_intelligence`, and `GET /api/v1/settings/public` gains `code_intelligence_available`, false until `SERENA_URL` and `SERENA_TOKEN` are both set (setting only one stops the API at startup). A migration adds `source_repositories.code_intelligence`, false for every existing repository. The worker now writes `code-intelligence.json` into `MIRROR_DIR` on every mirror run; the prune pass leaves it alone.
- **Git routes under load and failure** — a key lookup that fails (the database unreachable) answers a plain-text 503 with no challenge and is not counted against the rate limit; a `Basic` header that holds no credential gets the 401 challenge and is not counted either. Checks made at once share the failed-credential burst, and a request that finds every token held waits for a check to end instead of getting 429, so a host whose sessions fetch and push together is not refused for arriving together (bad keys from one address can still spend the burst). Only an exact `version=2` entry in `Git-Protocol` selects protocol v2.
- **No push cap in nginx** — nginx's `/git/` location no longer caps the request body (`client_max_body_size 0`), so `MIRROR_PUSH_MAX_BYTES` is the only push cap and raising it is enough. A nginx you keep elsewhere (a vendored copy of the compose files, your own proxy) needs the same change, or a push over its cap gets nginx's HTML 413.
- **Out-of-range sync intervals** — a `CI_SYNC_*` or `ISSUE_SYNC_*` interval outside the range the settings accept, or not whole seconds, falls back to its built-in default with a warning at start-up (the card no longer shows "the nearest" value). `MANUAL_INSTALL.md` and `.env.template` state each range.
- **Hosted copies** — serving sets `safe.directory` to the served mirror, so the API and the worker may run as different users. A mirror whose `weaver-layout` file holds a version Weaver does not know fails its sync with a clear error instead of being converted, is kept by prune, and answers a push with its own 409 text. The CI and issue syncs claim due repositories with `FOR NO KEY UPDATE ... SKIP LOCKED`, so several workers take different repositories at once.

## Security

- **Microsoft sign-in no longer links to existing accounts by email** — Microsoft Graph's `mail` and `userPrincipalName` can be set to any address by any Entra tenant's admin, so a Microsoft login whose email matched an existing user signed in as that user, admins included ("nOAuth"). Microsoft emails are now treated as unverified: Microsoft accounts already linked keep working, and a first Microsoft login with a new email still creates an account, but one whose email belongs to an existing user is refused. The same refusal applies to any provider that reports an email as unverified

# v0.4.1

A Cmd/Ctrl+K command palette that merges navigation with search, macOS development support, a hardened Go API with stricter validation and rate limiting, MCP server binaries cross-compiled for Linux, macOS, and Windows, and an MCPB bundle that now installs on Claude Desktop for macOS.

## New Features

- **Command palette (Cmd/Ctrl+K)** — one palette for navigation and search: jump to any section of the active project, your personal pages, preferences, System Settings, another project or another namespace, with entity results (work items, milestones, queues, teams, comments, attachments) for the active project below; a second Cmd/Ctrl+K or Escape closes it
- **Retired shortcuts** — `g k` is replaced by Cmd/Ctrl+K, and `g p` is gone: the project switcher itself is unchanged on the project badge in the nav, and the palette lists every project and namespace from anywhere. `g i`, `g o` and `/` are unchanged
- **macOS development support** — `README_DEV.md` with Colima setup; `install.sh` and Makefile made portable for macOS's default Bash 3.2; `GOPROXY` plumbed through Docker builds
- **Cross-platform MCP server binaries** — `taskwondo-mcp-linux-amd64`, `taskwondo-mcp-darwin-arm64`, and `taskwondo-mcp-windows-amd64.exe` built via Go cross-compile from any host
- **MCPB bundle for Claude Desktop on macOS** — bundle now ships both Windows and macOS (Apple Silicon) binaries via `platform_overrides`; previously Windows-only

## Improvements

- **Unified admin Directory page** — `/admin/users` and `/admin/project-overview` merged into `/admin/directory` with Users / Projects / Namespaces / Settings tabs; old routes redirect with `?tab=` query params
- **Go API hardening (TF-64)** — error code constants replacing ~460 literal strings across handlers; shared `parseUUIDParam` / `unmarshalField` / `unmarshalNullableUUID` helpers; functional-options DI for `WorkItemService`; `JOIN users` replaces correlated subqueries on the work items list path; partial indexes for soft-delete queries
- **Input validation and size limits** — enforced max title/description/label/custom-field sizes on work items; reject oversize FTS and semantic search queries
- **Rate limits on unauthenticated endpoints** — `/auth/{provider}` (OAuth URL) and `/invites/{code}` (invite info) were previously unlimited
- **Stricter resource-path matching** — `resourceFromPath` no longer false-matches a project key or namespace slug literally named `items`

## Bug Fixes

- Surface validation errors from `workitem` / `time-entry` / `queue` / `team` / `milestone` Update handlers (previously dropped silently when `json.Unmarshal` returned `nil`)
- Propagate `custom_fields` unmarshal errors so corrupt DB rows no longer deserialize to an empty map
- Check `RowsAffected()` errors in watcher, inbox, OAuth account, and stats repositories (previously discarded with `_`)

---

# v0.4.0

Customer portal with support queues, teams and on-call rotations, email-based namespace invites, password reset flow, a dedicated authentication preferences page, and a tab-based reorganization of project and namespace settings.

## New Features

- **Support queues with customer portal** — customers can submit and track tickets through a dedicated portal sidebar, with project stickiness, own-items search scoping, and role-scoped access
- **Teams** — group users into teams with member management, dedicated detail pages, and usage in escalation lists
- **On-call rotations** — define rotations with schedule projections, overrides, and team-aware escalation routing
- **Email-based namespace invites** — invite users to namespaces via email; pending invites shown in member lists and surfaced for registered users instead of auto-adding
- **Unified invites table** — `project_invites` and `namespace_invites` merged into a single invites table
- **Password reset flow** — self-service reset from the login screen
- **Authentication preferences page** — dedicated page in User Preferences for credentials and OAuth connections
- **Queue items redesign** — queue detail page now matches the work items list layout
- **Teams/queues/milestones search** — these entity types now appear in FTS and semantic search results
- **Search modal persistence** — query and results persist across open/close
- **On-call email context** — notification emails now include project context and a link to the schedule
- **Inbox refresh and filters** — refresh button on work items page, `work_item_id` filter on inbox, cross-namespace projects in inbox filter and New Item modal
- **Mailpit dev service** — local SMTP inbox for email testing in the dev environment

## Improvements

- **Settings reorganization** — Namespace Settings split into General/Users tabs, Project Settings split into tabs, Workflows page split into Workflow and Escalation tabs
- **Unified Add User search** — project Settings/Users merged into a single search field
- **Portal handling** — removed exclusive portal view; customer role uses the standard sidebar with portal routes
- **Browser tab title** — work item detail pages show the display ID
- **Team pages** — redesigned add-member flow, on-call buttons, and improved mobile responsiveness
- **Page spacing** — unified to `space-y-6` across all settings pages
- **Bulk preference fetch** — user preference requests deduped into one bulk call
- **Dependency pinning** — web dependencies pinned to exact versions from lockfile; Renovate config added for automated updates
- **Untagged image cleanup** — switched to `dataaxiom/ghcr-cleanup-action` with matrix fault tolerance
- **`make dev-stop`** — convenience target to stop all dev services

## Bug Fixes

- Fix post-accept redirect for project invites in non-default namespaces
- Fix notification email links for non-default namespaces
- Fix stale namespace slug in keyboard shortcut navigation
- Fix cross-namespace routing in CreateWorkItem modal and watchlist
- Fix infinite loading when opening cross-namespace work items
- Fix inbox icon not showing as active for completed work items
- Fix inbox project filter dropdown opening to wrong side
- Fix portal-only detection, stale project key, and admin render crash
- Fix role dropdown overflowing viewport when near bottom of page
- Fix vertical scrollbar on tab containers
- Add missing `search.entityType.team` i18n key across all languages
- Fix various flaky E2E tests (SPA transition race, namespace toggle conflicts, board view race, search modal timing, authentication tab-switch)

---

# v0.3.0

Namespace multi-tenancy, AI-powered semantic search, SLA breach monitoring with escalations, Prometheus observability, user profiles with avatars, admin dashboards, CI/CD with GitHub Actions, and 130+ commits across the full stack.

## New Features

- **Namespace multi-tenancy** — organize projects under namespaces with URL-scoped paths, custom icons/colors, ownership limits, per-user namespace filtering, and cross-namespace project switcher
- **Semantic search** — pgvector + Ollama embeddings with Ctrl+K global search modal, FTS fallback, deep-linking, and result snippets
- **Unified search endpoint** — combined FTS and semantic search behind `/api/v1/search` with status, display ID, and namespace in results
- **SLA breach monitoring** — email notification engine for SLA breaches with escalation lists, per-type assignment, and priority-based SLA targets
- **Prometheus metrics** — `/metrics` endpoint with gauge metrics for resource counts (projects, users, work items, etc.)
- **User profiles** — profile page with display name and avatar management, avatars shown across all UI locations
- **Milestone dashboard** — dedicated milestone page with stats API and progress visualization
- **Admin dashboard** — Projects & Namespaces inspection page with stats summary on the admin Projects page
- **System API keys** — resource-based permissions for system-level API keys (distinct from user API keys)
- **Email project invites** — invite users to projects via email with notification delivery
- **UI layout modes** — Expanded and Centered layout options for different screen preferences
- **Children progress** — parent work items show progress bar based on children completion
- **Activity graph time range** — custom time range selector with persistent period preference
- **Mention search modal** — replaced `@` autocomplete with mini search modal using unified search
- **Localized API errors** — API error messages returned with error keys for client-side i18n
- **Namespace deny list** — reserved slugs and project keys blocked from user creation

## Improvements

- **CI/CD pipeline** — GitHub Actions with build, test, smoke test, Docker publish to GHCR, nightly releases, and tagged versioned releases
- **Completed item styling** — strikethrough preference toggle and done/cancelled visual effect across all views (list, board, cards)
- **Unified top bar layout** — consistent search bar and action row across Inbox, Watchlist, and Work Items pages
- **Inbox enhancements** — project filter, refresh button with auto-refresh, highlight previously opened items, back-to-source navigation
- **Email notifications** — remaining notification types implemented, sent in user's preferred language, assignee names resolved in watcher emails
- **Board view** — navigation chevrons for horizontal scrolling, Backlog status ordering fix
- **Mobile responsiveness** — milestone in detail metadata, reworked mobile top bar, rem-based toolbar heights
- **Project privacy** — admin option to hide non-member projects, extended to filter namespaces
- **Project switcher** — all-namespaces toggle, show projects across all namespaces, auto-select current namespace in New Project modal
- **Search result navigation** — uses result's namespace for correct routing
- **Admin workflow routes** — moved system workflow endpoints to `/api/v1/admin/workflows`
- **User scoping** — `/api/v1/users` scoped to co-project members for privacy
- **API key rename** — ability to rename existing API keys
- **MCP server** — MCPB bundle for Claude Desktop on Windows, milestone filter and labels in `list_work_items`, namespace support
- **Expired token cleanup** — periodic background job to purge expired email verification tokens
- **Notification preferences** — "Added to project" notification moved to global preferences

## Bug Fixes

- Fix SLA ordering and backfill on policy creation
- Fix retroactive SLA notifications and duplicate email race condition
- Fix "Project not found" flash when switching namespaces
- Fix namespace icon not showing in New Project modal
- Fix sidebar namespace badge not showing after creation
- Fix duplicate `display_id` constraint violation across namespaces
- Fix namespace settings mobile icon spacing
- Fix mention modal positioning on scrolled pages
- Fix reporter name showing UUID for non-member users
- Fix missing `backlog → in_progress` workflow transition
- Fix "Back to..." link to return to source page instead of list
- Fix inbox search box losing focus while typing
- Fix refresh button height mismatch on mobile Inbox
- Fix attachment list filename overflow on mobile
- Fix modal header text overlapping action icons on mobile
- Fix top bar overflow on User Preferences on mobile
- Fix missing bottom border on DataTable
- Strengthen email validation in registration
- Backfill `resolved_at` for work items resolved before the field was managed
- Fix various flaky E2E tests (namespace, notifications, keyboard shortcuts, board view)

---

# v0.2.0

Major productivity features for daily work item management, project invite links, background job processing with NATS JetStream, an MCP server for AI tool integration, broader authentication options, and 100+ automated E2E tests.

## New Features

- **Time tracking** — log time entries on work items with duration, description, and start time
- **Work item watchers** — watch items and receive notifications on changes and comments
- **Personal inbox** — "Work Next" queue for triaging and prioritizing your own work, with reordering
- **Saved searches** — save and reorder work item filter combinations for quick access
- **Email notifications** — assignment and watcher notifications via SMTP
- **MCP server** — Model Context Protocol integration with full API coverage (work items, comments, relations, attachments, time entries, inbox, milestones)
- **Project invite links** — share a link to let users join a project with a specific role
- **Project activity graph** — stats timeline on the project overview page (feature-toggled)
- **Mermaid diagrams** — render mermaid syntax in markdown fields
- **Description preview** — expandable description snippets in list view
- **Async worker system** — background job processing with NATS JetStream
- **Email registration** — self-service sign-up with email verification, configurable in auth settings
- **OAuth providers** — GitHub and Microsoft OAuth sign-in alongside existing Discord and Google
- **OAuth provider ordering** — configure the display order of sign-in providers
- **Welcome onboarding** — carousel walkthrough for new users

## Improvements

- **Data export/import** replaced with `pg_dump`/`pg_restore` + `mc mirror` for reliability
- **Admin workflow management** in system settings
- **Viewer role enforcement** — read-only access, prevented from assignment
- **API key management** with scoped permissions in user preferences
- **Activity diffs** — full multiline diffs with line-level and word-level highlighting on click
- **Resizable table columns** with persistent widths per user
- **Assignee filter** shows project members with search
- **Status filter** quick-select links for Open and Closed
- **Multi-value milestone filter** with back-to-list persistence
- **Milestone cards** show time estimate/spent totals
- **Work item form** requires type selection before filling fields
- **Tooltips, click-to-copy, and visibility info** on work item detail page
- **Workflow status translations** in settings pages
- **Responsive card view** for screens under 1024px (tablets in portrait, phones)
- **E2E test infrastructure** — fully containerized Playwright tests with `make test-e2e`
- **i18n test** to detect untranslated keys automatically

## Bug Fixes

- Fix milestone progress counter using `resolved_at` instead of workflow category lookup
- Preserve original URL across login redirect
- Fix project member list overflow on mobile
- Fix OAuth toggle enabled without provider configuration
- Fix keyboard shortcut `g then i` navigating to wrong route
- Fix paste/drop image upload in comment edit mode
- Fix SLA color feedback when paused
- Auto-reset status when changing work item type across workflows
- Fix new work items defaulting to Backlog instead of Open
- Fix filter state persistence across navigation and reload
- Fix saved search dropdown causing filter row layout shift
- Fix milestone dropdown missing in mobile properties modal
- Fix relations form layout cropping on mobile
- Fix various mobile layout issues (comments, time entries, cards, sidebar, menus)

---

# v0.1.0

First public release of Taskwondo, a self-hosted project management and issue tracking tool.

## Core Platform

- **REST API** built in Go with JWT authentication and API key support
- **React frontend** with Tailwind CSS, served via Nginx
- **PostgreSQL** for data storage with auto-running migrations
- **MinIO/S3** for file attachment storage
- **Docker Compose** deployment with a single `install.sh` setup script
- **Manual installation** option with standalone binary and static web bundle

## Project Management

- Create multiple projects with unique keys (e.g. `PROJ`)
- Role-based membership: owner, admin, member
- Per-project workflows with customizable statuses and transitions
- Per-type workflow mappings (different workflows for tasks, bugs, etc.)
- Milestones with progress tracking and due dates
- Queues for organizing incoming work (support, alerts, feedback)

## Work Items

- Tasks, bugs, stories, and epics with sequential per-project numbering (PROJ-1, PROJ-2, ...)
- Priority levels, complexity estimation, labels, assignees, and due dates
- Full-text search across titles and descriptions
- Cursor-based pagination with filtering by type, priority, status, assignee, and milestone
- Sortable columns in list view
- Kanban board view with drag-and-drop status changes
- Comments with markdown support, edit history, and paste-to-upload
- Work item relations (blocks, relates to, duplicates) with cross-project support
- Activity timeline with field change diffs
- File attachments with preview modal and inline images
- Copy work item summary as markdown
- SLA tracking with business hours, timezone support, and deadline column

## Authentication & Security

- Email/password login with bcrypt hashing
- Discord OAuth integration (optional)
- JWT tokens with configurable expiry and refresh
- API keys (`twk_` prefix) with SHA-256 hashed storage
- Rate limiting on auth endpoints
- Admin-only workflow and system mutations

## User Experience

- Dark theme with system, light, and dark modes
- Configurable font size (small, normal, large)
- Collapsible sidebar with keyboard shortcuts (`?` for help modal)
- Project switcher modal with arrow key navigation
- Inline editing for titles, descriptions, and metadata fields
- Comment draft preservation across tab switches
- `@` mention links to projects and work items
- Responsive mobile layout with touch-friendly controls

## Internationalization

9 languages: English, Portuguese, Spanish, French, German, Japanese, Chinese, Korean, and Arabic (with RTL support).

## Administration

- System settings with configurable brand name
- User management: create users, set roles, temporary passwords
- Data export/import for backup and restore
