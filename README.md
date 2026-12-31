# Weaver — Self-Hosted Task & Project Management [![CI](https://github.com/aidan-bailey/weaver/actions/workflows/ci.yml/badge.svg)](https://github.com/aidan-bailey/weaver/actions/workflows/ci.yml)

A self-hosted, open-source project management and issue tracking platform. Namespaces, kanban boards, customizable workflows, semantic search, email notifications, AI integration via MCP, and 9 languages — all included out of the box. Deploy with a single Docker Compose command.

Weaver is a fork of [Taskwondo](https://github.com/marcoshack/taskwondo) by Marcos Hack, being integrated with [loom](https://github.com/aidan-bailey/loom) as its runner. See [NOTICE.md](NOTICE.md).

## Screenshots

<p align="center">
  <img src="docs/screenshots/weaver-project-overview.png" width="46%" />
  <img src="docs/screenshots/weaver-workitems.png" width="46%" />
  <img src="docs/screenshots/weaver-milestone-dashboard.png" width="46%" />
  <img src="docs/screenshots/weaver-systemsettings-authentication.png" width="46%" />
</p>


<p align="center">
  <img src="docs/screenshots/weaver-mobile-project_overview.png" width="15%" />
  <img src="docs/screenshots/weaver-mobile-items.png" width="15%" />
  <img src="docs/screenshots/weaver-mobile-item-activities.png" width="15%" />
  <img src="docs/screenshots/weaver-mobile-milestones.png" width="15%" />
  <img src="docs/screenshots/weaver-mobile-milestones-details.png" width="15%" />
  <img src="docs/screenshots/weaver-mobile-workflows.png" width="15%" />
</p>

See [more screenshots](docs/overview.md) for a full walkthrough of features.

## Features

### Projects & Organization

- **Namespaces** for multi-tenant workspaces with icons, colors, and role-based membership
- **Projects** with role-based membership (owner, admin, member) and unique keys (e.g. `PROJ`)
- **Milestones** with progress tracking, due dates, and stats dashboard
- **Queues** for organizing incoming work (support, alerts, feedback)

### Work Items

- **Tasks, bugs, tickets, feedback, and epics** with per-project sequential numbering (`PROJ-1`, `PROJ-2`)
- **Parent/child hierarchy** with child progress tracking
- **Complexity levels** (low, medium, high, extra high)
- **Time tracking** with descriptions per entry

### Views & Search

- **Kanban board** with drag-and-drop status changes, or list view with sortable columns
- **Command palette** (Cmd/Ctrl+K) — jump to any page, project or namespace, plus search with semantic search (pgvector + Ollama) and full-text fallback
- **Personal Inbox** with reordering, project filter, and auto-refresh
- **Watchlist** page for tracked items with list and board views
- **Milestone dashboard** with status breakdown and progress visualization
- **Activity timeline** with field change diffs
- **Activity graph** with custom time range selector

### Collaboration

- **Comments** with markdown, edit history, and paste-to-upload images
- **@ mentions** for referencing projects and work items
- **Relations** — blocks, relates to, duplicates — with cross-project support
- **Watchers** with change notifications
- **Email notifications** in the user's preferred language
- **Phone notifications**: Weaver can be added to a phone's Home Screen and opens like an app, and buzzes the phone when something on your Feed (an agent session or an item chat waiting on you) has waited for a minute; answer within the minute and it stays quiet. Setup: [MANUAL_INSTALL.md § 14](MANUAL_INSTALL.md#14-phone-notifications-optional)
- **Email-based project invites** with invite codes

### Files & Content

- **File attachments** with preview modal and inline images
- **Copy as Markdown** for work item summaries
- **Data export/import** for backup and restore

### Workflows

- **Customizable workflows** — define statuses, transitions, and per-type workflow mappings
- **SLA tracking** with business hours, timezone support, and deadline indicators

### Authentication & Security

- **JWT + API keys** (`wvk_` prefix) for programmatic access
- **OAuth login** — Discord, Google, GitHub, Microsoft
- **System API keys** with per-resource permissions and expiration
- **Email verification** with invite code support
- **Rate limiting** on authentication endpoints

### Integrations & Monitoring

- **MCP server** for AI/LLM integration: 30 tools that read and change many things per call
- **Prometheus metrics** endpoint with resource count gauges
- **GitHub CI**: the worker keeps a read-only copy of the GitHub Actions runs of the repositories your projects use, with the jobs of the runs it sees running or failed and the end of each failed job's log, and a CI page at project, namespace and Global level shows each default branch's latest runs and the recent runs of every branch. The sync only reads. Setup: [MANUAL_INSTALL.md § 5](MANUAL_INSTALL.md#github-ci)
- **Server activity log**: every API call and every action Weaver takes on its own (agent sessions, transition actions, assistant runs, worker tasks), stored with its caller, namespace and outcome and shown on a Logs page to system admins and, for their own namespace, to namespace owners and admins. Retention by age and size; no bodies, query strings or credentials are stored. Settings: [MANUAL_INSTALL.md § 5](MANUAL_INSTALL.md#server-activity-log)
- **Loom agent sessions** (optional): start a [loom](https://github.com/aidan-bailey/loom) agent from a work item, then answer its questions and reply in the Agents panel, beside any page
- **AI assistant** (optional, admins only): a chat panel on the right of every page that reads and changes Weaver through its MCP tools, using Claude Code signed in to your own Claude account; it sees the page you're on and asks before every change. Setup: [MANUAL_INSTALL.md § 10](MANUAL_INSTALL.md#10-ai-assistant-optional)
- **Code intelligence** (optional): a service that runs Serena language servers over the default branch of the mirrored repositories an admin switches on, so symbol lookups cost memory once per repository. Setup and the trust warning: [MANUAL_INSTALL.md § 12](MANUAL_INSTALL.md#12-code-intelligence-serena-optional)
- **Code graphs** (optional): a map of the files, functions and types in the default branch of the mirrored repositories an admin switches on, how they link and which belong together, to browse on a repository's Code graph tab and for agents to ask; the worker builds it, with no language model involved. Setup and the trust warning: [MANUAL_INSTALL.md § 15](MANUAL_INSTALL.md#15-code-graphs-optional)

### Customization & UI

- **9 languages** — English, Portuguese, Spanish, French, German, Japanese, Chinese, Korean, Arabic (RTL)
- **Dark mode**, configurable font size, expanded/centered layout modes
- **Configurable brand name** in system settings
- **Keyboard shortcuts**, responsive mobile layout

## Tech Stack

| Component | Technology |
|-----------|------------|
| API | Go (chi router) |
| Database | PostgreSQL 16 |
| Frontend | React + TypeScript + Vite + Tailwind CSS |
| Storage | S3-compatible ([Silo](https://github.com/pgsty/silo), a MinIO fork, included) |
| Events | NATS JetStream |
| Auth | JWT + API keys, optional OAuth (Discord, Google, GitHub, Microsoft) |
| Deployment | Docker Compose (5 containers) |

## Quick Start

```bash
git clone https://github.com/aidan-bailey/weaver.git
cd weaver
./install.sh --docker    # generates .env, pulls images, starts services
```

Then open [http://localhost:3000](http://localhost:3000) and log in with the admin credentials printed by the installer.

To start Weaver automatically on boot, install the included systemd service:

```bash
sudo cp docker/weaver.service /etc/systemd/system/
sudo sed -i "s|/path/to/your/weaver|$(pwd)|" /etc/systemd/system/weaver.service
sudo systemctl daemon-reload
sudo systemctl enable --now weaver
```

For manual installation without Docker, see [MANUAL_INSTALL.md](MANUAL_INSTALL.md).

**Upgrading an install that still runs `minio/minio`?** MinIO no longer publishes its
images, and the stack now uses Silo. Follow
[docs/minio-to-silo-migration.md](docs/minio-to-silo-migration.md) to switch in place
without losing attachments.

## MCP Server

Weaver includes an [MCP server](https://modelcontextprotocol.io/) with 30 tools for AI/LLM integration — find, read and change work items, comments, relations, attachments, time entries, the inbox, projects, milestones, queues, labels, workflows, repository code, its symbols and its code graph, memories and GitHub CI runs from any MCP-compatible client. Each tool takes lists, so one call reads or changes many things, and takes names (`TF-141`, `acme/TF-141`, an email, a milestone's name) where an ID would need a lookup first.

**Downloads** — available on the [Releases](https://github.com/aidan-bailey/weaver/releases) page:

- `weaver-mcp-linux-amd64` — MCP server binary (Linux/amd64)
- `weaver-mcp-darwin-arm64` — MCP server binary (macOS/arm64, Apple Silicon)
- `weaver-mcp-windows-amd64.exe` — MCP server binary (Windows/amd64)
- `weaver.mcpb` — MCP bundle for [Claude Desktop](https://claude.ai/download) (Windows + macOS)

The MCP server connects to a running Weaver instance via API key. Set the `WEAVER_URL` and `WEAVER_API_KEY` environment variables, then run the binary as a stdio transport.

### Configuring Claude Code

After downloading the MCP binary for your platform (e.g. `weaver-mcp-darwin-arm64` on Apple Silicon), make it executable and register it with Claude Code at user scope so it's available across all your projects:

```bash
# 1. Move the binary somewhere on your PATH and make it executable
chmod +x ~/Downloads/weaver-mcp-darwin-arm64
mv ~/Downloads/weaver-mcp-darwin-arm64 /usr/local/bin/weaver-mcp

# 2. Generate an API key from Weaver: User Menu → Preferences → Authentication → API Keys

# 3. Register the server with Claude Code at user scope
claude mcp add weaver \
  --scope user \
  --env WEAVER_URL=https://your-instance.example.com \
  --env WEAVER_API_KEY=wvk_your_api_key_here \
  -- weaver-mcp
```

Verify the server is registered and reachable:

```bash
claude mcp list
```

For Claude Desktop, download the `weaver.mcpb` bundle from the [Releases](https://github.com/aidan-bailey/weaver/releases) page and open it — Claude Desktop will prompt for the URL and API key during install.

## Development

See [README_DEV.md](README_DEV.md) for development setup instructions (Docker, Colima on macOS, running tests, etc.).

## License

MIT
