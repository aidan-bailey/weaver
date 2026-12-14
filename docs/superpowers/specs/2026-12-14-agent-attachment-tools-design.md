---
status: implemented
item: ADEVT-876
---

# Attachment upload and read for Weaver agents

## Why

The Designer (ADEVT-877) and the Planner (ADEVT-952) run in Weaver's assistant runner. They must
upload `spec.md` and `plan.md` to their item, and read the earlier versions when they revise them
(ADEVT-744 decisions 5, 11 and 13). The runner's process has no files and no shell, so the MCP
server's `upload_attachment` and `download_attachment`, which read and write local paths, can't
serve them. Tests also keep those tools (kind `local`) out of every runner set.

## Goals

- An upload that carries the file's content in the call, and a read that returns it in the result.
- A runner tool set the Designer and the Planner both start on, holding these tools.
- Size limits, stated in the tools' descriptions.

## Non-goals

- The Designer and the Planner themselves (ADEVT-877, ADEVT-952), and `show_screen` (ADEVT-875).
- Giving the Assistant these tools (ADEVT-874 ruling 19). The `assistant` and `reader` sets don't
  change.
- Remote MCP's serve mode (`docs/specs/remote_mcp.md`, draft).
- Reading images or other binary files.

## Anti-goals

- No runner set may read or write a file on the runner's machine.
- The file-path tools keep working for Claude Code and loom agents, unchanged.
- A long attachment must never come back as a result Claude Code saves to a file, which the runner's
  model can't read.

## Approaches

Which set carries the tools:

- **A. One new shared set, `author` (picked).** The reader's tools, `add_comments` for the hand-off,
  and the two new tools. Both agents start on it; ADEVT-877 adds `show_screen` when ADEVT-875 lands.
  It can be shown working here, with a custom agent on the set.
- B. Two sets, `designer` and `planner`. Identical until `show_screen` arrives; twice the lists
  and tests.
- C. The tools in no set, with the sets left to ADEVT-877 and ADEVT-952. Smallest, but this item's
  "done when" can't be shown.

Aidan picked A on 2026-12-14.

## The design

### Two new MCP tools

They get new names because a tool has one kind in `mcp/toolset.json`, and the file-path tools stay
`local`.

**`add_attachments`** (kind `write`; asks first, like every write). It takes `attachments`, a list
of up to `maxTargets` entries, each with:

- `item`: `KEY-N` or `namespace/KEY-N`;
- `filename`: required, checked by the API as today;
- `content` (UTF-8 text) or `content_base64` (any bytes): exactly one;
- `content_type`: optional;
- `comment`: optional.

Each entry's file is at most **1 MiB** after decoding. An entry over the limit, or with both or
neither content field, is refused before any request. Entries are reported one by one through
`report`, and one failure doesn't stop the rest. Each result names the attachment's ID.

Plain `content` is the main path, because the model has no shell: writing base64 itself costs a
third more output, and one wrong character corrupts the file with no error. `content_base64` stays
for the rare binary file. This differs from ADEVT-876's original scope, which named
`content_base64` alone. It was proposed with option A and not objected to, so approving this
document confirms it.

**`read_attachments`** (kind `read`; never asks). It takes `item` and `attachments`, a list of
`{attachment_id, start_line, end_line}`, the way `read_code` takes `paths`. It returns each file as
text, with line numbers, built with `output` (`mcp/budget.go`), so the result stays under
`maxResultChars`. A file cut short ends with the `start_line` that continues it. Plans in this repo
run to 180 KB, so a long one takes several calls.

- **Text means the bytes**: valid UTF-8 with no NUL byte. The stored content type can't decide it,
  because today's `upload_attachment` stores every file as `application/octet-stream` (Go's
  `multipart.CreateFormFile`).
- **Any other file** answers with its filename, type and size, and says it can't be read here.
- **A file over 1 MiB** answers with its size and names the item to open in the web app, without
  downloading it. (Planning changed this from "the item's web link", which would cost a request
  per call for the item's URL.)

### The `author` tool set

- **Tools**: the reader's tools, `add_comments`, `add_attachments` and `read_attachments`.
- **No-ask**: reads only, so uploads and comments ask, by the chat's approvals.
- **It is a runner set**: it's in `runnerSets` (so `find_items` has `query`), in `ToolSets`
  (`api/internal/assistant/toolsets.go`) and in the E2E stub's `tool_sets`.
- **Custom agents can pick it** through the admin options, like `reader`.

### Unattended runs

`add_attachments` is classified `allowed` in `DecideUnattended`, so the Planner's unattended first
turn (ADEVT-952, through ADEVT-919) can upload `plan.md`. An upload adds a file and can't touch
status, assignee or due date. The classification test widens from the `assistant` set to the write
tools of every runner set.

## My calls

- The names `author`, `add_attachments` and `read_attachments`, plural like `add_comments`, taking
  lists as `mcp/CLAUDE.md` requires.
- The 1 MiB limit both ways: far above what the Designer and Planner write, and a model writes at
  most a few hundred KB in one call anyway. The API's own `MAX_UPLOAD_SIZE` still applies.
- **Content type** when none is given: from the filename's extension (`.md` is `text/markdown`), else
  `text/plain; charset=utf-8` for `content` and `application/octet-stream` for `content_base64`.
  The API's `sanitizeContentType` still applies.
- **`read_attachments` takes IDs, not filenames.** The Planner finds the newest `spec.md` with
  `get_items` and its `attachments` section, and the hand-off names its ID (ADEVT-952).
- **The new tools stay out of `full` and `agent`**: those sets have the file-path tools, and every
  tool there costs every Claude Code session its definition.
- **`remote_mcp.md` gets one line**: serve mode can register these tools in place of the file-path
  ones.

## Done when

An agent on the `author` set, made through the admin API, uploads a markdown file to its item and
reads it back. Shown by the MCP tests against a fake API, by an E2E check that the agent's turn
starts on `author`, and by a manual run of the MCP server with `WEAVER_TOOLSET=author` against a
real API. That run lists the tools, uploads, reads back and compares. A real runner turn is added if
a runner is available.

## Left to the builder

- The tool descriptions' wording, within `maxDefinitionBytes`.
- The result line formats, matching `read_code`'s and `add_comments`'s.
- The guide updates: `docs/claude/assistant-agents.md` and `docs/claude/adding-an-mcp-tool.md`,
  `mcp/CLAUDE.md`'s set list, and `docs/ARCHITECTURE.md`'s tool-set line.
