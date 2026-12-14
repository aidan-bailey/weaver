# Agent attachment tools Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Two MCP tools that move an attachment's content inside the call (`add_attachments`, `read_attachments`), and a runner tool set, `author`, that the Designer and the Planner start on.

**Architecture:** The tools live in the MCP module (`mcp/`), call the API's existing attachment routes (multipart upload, list, download), and never touch a local file. The `author` set is listed in `mcp/toolset.json` and mirrored in the runner's table (`api/internal/assistant/toolsets.go`); cross-module tests hold the two together. Tasks 1 and 2 add the tools in no set, so every cross-module test stays green until Task 3 creates the set everywhere at once.

**Tech Stack:** Go 1.25 (`mark3labs/mcp-go`, `mime/multipart`), Playwright E2E with the assistant stub.

**Spec:** `docs/superpowers/specs/2026-12-14-agent-attachment-tools-design.md`

## Global Constraints

- The limit is 1 MiB per file, both ways: `maxInlineAttachmentBytes = 1 << 20` (1,048,576 bytes), checked after base64 decoding.
- Tool names and kinds: `add_attachments` is `write`, `read_attachments` is `read`. The set is named `author`.
- No runner set gets a `local` tool. `upload_attachment` and `download_attachment` behave exactly as today.
- The `assistant` and `reader` sets don't change, and the Assistant's prompt goldens stay byte-identical.
- Every read result stays under `maxResultChars` (40,000), built with `output` (`mcp/budget.go`).
- Commits are prefixed `[ADEVT-876]`, with no `Co-Authored-By` trailer. Stage by path, never with `git add -A` or `.`.
- Go runs through `nix develop -c` (mise isn't installed on this machine). Tests and builds go through `loom job run`, in the foreground, with `--mem 3` for package tests and `--mem 4` for `make test`.

## Review Focus

1. **Base64 wrapped in newlines**, as models often write it: it decodes after whitespace is stripped (Task 1, `TestAddAttachments_DecodesBase64`).
2. **A filename with a quote or non-ASCII characters** reaches the API unchanged (Task 1, `TestAddAttachments_FilenameReachesTheAPIUnchanged`).
3. **A markdown file stored as `application/octet-stream`**, as every file from today's `upload_attachment` is, still reads as text (Task 2, `TestReadAttachments_ReturnsTextWithLineNumbers`).
4. **A listing whose `size_bytes` is smaller than the body**: the download stops at the limit and the entry fails (Task 2, `TestReadAttachments_DownloadOverTheLimitFails`).
5. **One line longer than the result's room** (minified JSON): its start shows, and the result says it's cut (Task 2, `TestReadAttachments_OneLongLineIsCut`).

---

### Task 1: `add_attachments` and the client's inline upload

**Files:**
- Create: `mcp/tool_attachments.go`, `mcp/tool_attachments_test.go`
- Modify: `mcp/client.go` (`UploadAttachment`, lines 522-591)
- Modify: `mcp/main.go` (`toolImpls`), `mcp/toolset.json`
- Modify: `mcp/tool_local_test.go` (`TestUploadAttachment_ResolvesAQualifiedItem`)

**Interfaces:**
- Produces: `const maxInlineAttachmentBytes = 1 << 20` (in `mcp/tool_attachments.go`).
- Produces: `func (c *Client) UploadAttachmentContent(projectKey string, itemNumber int, filename, contentType string, content []byte, comment string) (*Attachment, error)`.
- Produces: `func inlineContentType(filename, given string, isBase64 bool) string`.
- Produces: `func addAttachmentsTool(string) mcp.Tool` and `func handleAddAttachments(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error)`.

- [ ] **Step 1: Write the failing tests** in `mcp/tool_attachments_test.go`, with `newFakeAPI`, `api.projects("acme/TF")` and `runTool`, and no `t.Parallel()`:
  - **`TestAddAttachments_UploadsTextAsGiven`**:
    - Input: one entry `{item: "acme/TF-7", filename: "spec.md", content: "# Spec\n\nno trailing newline", comment: "Design"}`, handled at `POST /api/v1/acme/projects/TF/items/7/attachments`.
    - The part's bytes equal the content exactly, `header.Filename == "spec.md"`, the part's `Content-Type` is `text/markdown; charset=utf-8`, and `comment == "Design"`.
    - The result contains `Done: 1 of 1.`, `acme/TF-7: added spec.md` and `ID att1`.
  - **`TestAddAttachments_DecodesBase64`**:
    - Input: the bytes `{0x89, 'P', 'N', 'G', 0, 1}`, base64-encoded, with a `\n` inserted after every 4 characters, as `shot.png`.
    - The exact bytes are sent, with part type `image/png`.
    - A second entry with `content_type: "image/x-test"` is sent with that type.
  - **`TestAddAttachments_FilenameReachesTheAPIUnchanged`**: the filenames `spec "v2".md` and `план.md` arrive as `header.Filename` unchanged.
  - **`TestAddAttachments_RefusesBadBatchesBeforeAnyRequest`**. Each of these cases gives `isErr == true` and `len(api.requests()) == 0`, and each per-entry case's message contains `attachments[0]`:
    - no entries;
    - `maxTargets+1` entries;
    - both `content` and `content_base64`;
    - neither;
    - an empty item;
    - an empty filename;
    - `content_base64: "@@@"`;
    - `content` of `maxInlineAttachmentBytes+1` bytes, where the message also contains `1 MiB`.
  - **`TestAddAttachments_OneFailureDoesNotStopTheRest`**: of two entries, the first's POST fails with 404 (`api.fails`) and the second succeeds. The result contains `Done: 1 of 2; 1 failed`, `FAILED` and the second's `added`.
  - **`TestAddAttachments_Definition`**: the schema is valid JSON, the description contains `1 MiB` and `nothing is rolled back`, and the schema has no `file_path`.
  - **Extend `TestUploadAttachment_ResolvesAQualifiedItem`** to assert that the part's `Content-Type` is still `application/octet-stream`, so the file-path tool is unchanged.

- [ ] **Step 2: Run them and see them fail**

Run: `loom job run --mem 3 -d "mcp add_attachments tests" -- nix develop -c sh -c 'cd mcp && go test -race -run "TestAddAttachments|TestUploadAttachment" ./...'`
Expected: a build failure, `undefined: handleAddAttachments`.

- [ ] **Step 3: Implement**
  - **`client.go`**:
    - Move the multipart body of `UploadAttachment` into `func (c *Client) uploadAttachment(projectKey string, itemNumber int, filename, contentType string, r io.Reader, comment string) (*Attachment, error)`. It writes the part with `writer.CreatePart(textproto.MIMEHeader{"Content-Disposition": {multipart.FileContentDisposition("file", filename)}, "Content-Type": {contentType}})`.
    - `UploadAttachment` opens the file and passes `filepath.Base(filePath)` and `"application/octet-stream"`, which is what `CreateFormFile` set before.
    - `UploadAttachmentContent` passes `bytes.NewReader(content)`.
  - **`inlineContentType`**:
    - A given type, trimmed, wins.
    - Otherwise `.md` and `.markdown` are `text/markdown; charset=utf-8`, and `.txt` is `text/plain; charset=utf-8`. These two are checked first because `mime.TypeByExtension` depends on the host's MIME files.
    - Then `mime.TypeByExtension` of the lowercased extension.
    - Otherwise `text/plain; charset=utf-8` for `content`, and `application/octet-stream` for `content_base64`.
  - **The handler**:
    - It binds `attachments: [{item, filename, content *string, content_base64 *string, content_type, comment}]`. Pointers tell an absent field from `""`.
    - It runs `checkTargets(n, "attachments")`, then checks and decodes every entry before any request.
    - Base64 is decoded with whitespace removed (`strings.Join(strings.Fields(s), "")`) and `base64.StdEncoding`.
    - Uploads run in order through `report`: `rep.fail(item+" "+filename, err)` on a failure, and `rep.ok("%s: added %s (%s, %d bytes), ID %s", showItem(c, loc), a.Filename, a.ContentType, a.SizeBytes, a.ID)` on success.
  - **The description**: plain text goes in `content`, `content_base64` is for binary files, exactly one per file, at most 1 MiB, and nothing is rolled back. Keep it within `maxDefinitionBytes`.
  - **`main.go`**: add `"add_attachments": {addAttachmentsTool, handleAddAttachments}`.
  - **`toolset.json`**: add `{"name": "add_attachments", "kind": "write", "sets": []}` after `add_comments`. Task 3 gives it its set.

- [ ] **Step 4: Run the module's tests**

Run: `loom job run --mem 3 -d "mcp tests" -- nix develop -c sh -c 'cd mcp && go test -race ./...'`
Expected: PASS, including `TestToolImpls_MatchToolsetJSON` and `TestToolSpecs_Consistent`.

- [ ] **Step 5: Commit**

```bash
git add mcp/tool_attachments.go mcp/tool_attachments_test.go mcp/client.go mcp/main.go mcp/toolset.json mcp/tool_local_test.go
git commit -m "[ADEVT-876] MCP: add_attachments, an upload with the content in the call"
```

### Task 2: `read_attachments`, the in-memory download, and a shared line renderer

**Files:**
- Modify: `mcp/tool_read_code.go` (`readCodeFile`, lines 285-343)
- Modify: `mcp/client.go` (`DownloadAttachment`, lines 1161-1194)
- Modify: `mcp/tool_attachments.go`, `mcp/tool_attachments_test.go`, `mcp/main.go`, `mcp/toolset.json`

**Interfaces:**
- Consumes: `maxInlineAttachmentBytes` (Task 1).
- Produces: `func addNumberedLines(o *output, head string, lines []string, first, total, wantEnd int) (cont int, started bool)`. This is `readCodeFile`'s numbering and cutting, moved out unchanged. It writes `head`, then `Lines a-b of N`, then rows formatted `%6d\t%s`, numbered from `first`. A single line too long for the room has its start printed with the `[Line n is cut: …]` note. A cut ends with `[Cut: lines X-Y not shown. Continue with start_line=X.]`. It returns `cont == 0` when every line up to `wantEnd` was shown, and `started == false` when nothing fit (room under `readCodeMinRoom`). `readCodeFile` keeps its binary and empty messages and calls it.
- Produces: `func (c *Client) DownloadAttachmentContent(projectKey string, itemNumber int, attachmentID string, max int64) ([]byte, error)`. It reads at most `max+1` bytes, and errors with `larger than` when the body passes `max`. It shares the request with `DownloadAttachment` through `func (c *Client) openAttachment(projectKey string, itemNumber int, attachmentID string) (*http.Response, error)`.
- Produces: `func readAttachmentsTool(string) mcp.Tool` and `func handleReadAttachments(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error)`.

- [ ] **Step 1: Write the failing tests.** The listing route is `GET /api/v1/acme/projects/TF/items/7/attachments`, and a download is `GET …/attachments/<id>`. Register only the downloads a test expects, since the fake fails on any other request.
  - **`TestReadAttachments_ReturnsTextWithLineNumbers`**: the listing has `{id: "att1", filename: "spec.md", content_type: "application/octet-stream", size_bytes: 16}`, and the body is `# Spec\nline two\n`. The result contains `## spec.md · att1`, `Lines 1-2 of 2`, `     1\t# Spec` and `     2\tline two`.
  - **`TestReadAttachments_PagesALongFile`**:
    - The file is 5,000 lines of 40 characters. The result is at most `maxResultChars`, and contains `Continue with start_line=N` and `read_attachments {"item":"acme/TF-7","attachments":[{"attachment_id":"att1","start_line":N}]}`.
    - Calling again with that `start_line` starts at `%6d\t` of line N.
  - **`TestReadAttachments_ManyFilesStayUnderTheLimitAndNameWhatIsLeftOut`**: of two 300 KB files, the result is at most `maxResultChars`, and the trailer names the second as not reached.
  - **`TestReadAttachments_BinaryAndOverLimitAreDescribed`**:
    - A body with a NUL byte answers with `not text`.
    - A listing with `size_bytes: 2 << 20` answers with `over the 1 MiB` and the item `acme/TF-7`, with no download registered for it.
    - The call is not an error.
  - **`TestReadAttachments_OneLongLineIsCut`**: a single 100,000-character line gives a result containing `is cut:`.
  - **`TestReadAttachments_StartLinePastTheEnd`**: `start_line: 9` on a 2-line file answers with `No lines in that range; the file has 2 lines.`
  - **`TestReadAttachments_UnknownIDFails`**: an ID not in the listing gives `isErr == true`, with text containing `has no attachment`.
  - **`TestReadAttachments_DownloadOverTheLimitFails`**: the listing says 10 bytes, but the body is `maxInlineAttachmentBytes+1` bytes. The entry's text contains `FAILED` and `larger than`.
  - **`TestReadAttachments_RefusesBadArgsBeforeAnyRequest`**: each case gives `isErr` with no requests:
    - no item;
    - no attachments;
    - an empty `attachment_id`;
    - `start_line: -1`;
    - `end_line` before `start_line`.
  - **`TestReadAttachments_Definition`**: the schema is valid JSON, the description contains `1 MiB` and `start_line`, and the schema has no `file_path`.

- [ ] **Step 2: Run them and see them fail**

Run: `loom job run --mem 3 -d "mcp read_attachments tests" -- nix develop -c sh -c 'cd mcp && go test -race -run TestReadAttachments ./...'`
Expected: a build failure, `undefined: handleReadAttachments`.

- [ ] **Step 3: Implement.** Extract `addNumberedLines` first, and keep `read_code`'s tests (`mcp/tool_code_test.go`) green before going on. Then the handler:
  - **Checks**: it checks the arguments and runs `checkTargets(n, "attachments")`, then calls `resolveItem` and `ListAttachments` once.
  - **Downloads**: it downloads only the entries found in the listing with `SizeBytes <= maxInlineAttachmentBytes`, through `parallelMap`.
  - **Rendering**, in the order asked:
    - **Not found**: `FAILED`, saying `<item> has no attachment <id>`.
    - **Over the limit**: its size, `over the 1 MiB this tool reads`, and to open `<item>` in the web app.
    - **Not text** (not `utf8.Valid`, or holding a NUL byte): its filename, type, size, and `not text`.
    - **Empty**: `The file is empty.`
    - **Start past the end**: read_code's `No lines in that range` text.
    - **Otherwise**: `addNumberedLines`, with head `## <filename> · <id> · <n> bytes`, after splitting the way `readCodeFile` splits.
  - **Continuation**: as `handleReadCode` does it. Pending entries go in a `next` list; the trailer names the entries not reached and gives the exact `read_attachments` call when it is ≤1,200 bytes.
  - **Errors**: the result is an MCP error only when every entry failed. Not-text and over-limit entries are answers, not failures.
  - **`main.go`**: add `"read_attachments": {readAttachmentsTool, handleReadAttachments}`.
  - **`toolset.json`**: add `{"name": "read_attachments", "kind": "read", "sets": []}` after `read_code`.

- [ ] **Step 4: Run the module's tests**

Run: `loom job run --mem 3 -d "mcp tests" -- nix develop -c sh -c 'cd mcp && go test -race ./...'`
Expected: PASS, the `TestReadCode` tests included.

- [ ] **Step 5: Commit**

```bash
git add mcp/tool_attachments.go mcp/tool_attachments_test.go mcp/tool_read_code.go mcp/client.go mcp/main.go mcp/toolset.json
git commit -m "[ADEVT-876] MCP: read_attachments, paged text of an attachment in the result"
```

### Task 3: The `author` tool set, everywhere a set is listed

**Files:**
- Modify: `mcp/toolset.json`, `mcp/toolset.go`, `mcp/server_test.go`, `mcp/foundation_test.go` (`TestResolveToolSet`)
- Modify: `api/internal/assistant/toolsets.go`, `api/internal/assistant/toolsets_test.go`
- Modify: `api/internal/assistant/unattended.go`, `api/internal/assistant/unattended_test.go`
- Modify: `api/internal/assistant/runner/summary.go`, `api/internal/assistant/runner/summary_test.go`, `api/internal/assistant/runner/args_test.go:275`
- Modify: `api/internal/service/assistant_agent_test.go:746` (`TestAssistantAgentOptions`)
- Modify: `test/e2e/stubs/assistant/server.mjs:503`, `test/e2e/tests/admin/assistant-agents-dock.spec.ts`

**Interfaces:**
- Consumes: the two tools of Tasks 1 and 2.
- Produces: the MCP set `setAuthor = "author"`, and in the API `assistant.ToolSetAuthor = "author"`, the third entry of `assistant.ToolSets`.

- [ ] **Step 1: Write the failing tests**
  - **`mcp/server_test.go`, `TestNewServer_AuthorRegistersItsTools`**: the sorted tools are exactly `add_attachments, add_comments, find_items, find_memories, find_references, find_symbols, find_users, get_items, get_projects, get_symbols, get_workflows, read_attachments, read_code, search_code`.
  - **`TestResolveToolSet`**: `author` resolves to `setAuthor`.
  - **`toolsets_test.go`**:
    - `TestToolSetNames_FollowTheTable` expects `[ToolSetAssistant, ToolSetReader, ToolSetAuthor]`.
    - New, `TestToolSet_AuthorAsksForItsWrites`: `NoAsk()` is the read tools of `readTools` followed by `read_attachments`, `AlwaysAsk()` is empty, and `Asks()` is true.
  - **`unattended_test.go`**:
    - Rename `TestDecideUnattended_ClassifiesEveryAssistantWriteTool` to `TestDecideUnattended_ClassifiesEveryRunnerWriteTool`, and make it iterate `ToolSets` instead of reading the `assistant` set from `toolset.json`. Every write or delete tool of every set has a row, and every row is a write or delete tool of some set.
    - Add a `TestDecideUnattended` case: `add_attachments` with any input is allowed.
  - **`summary_test.go`**:
    - Rename `TestToolTargets_NameAssistantTools` to `TestToolTargets_NameRunnerTools`, checking each tool is in some set of `assistant.ToolSets`.
    - Add a `TestSummarize` case: `add_attachments` with `{"attachments":[{"item":"acme/TF-7","filename":"spec.md","content":"# Spec"}]}` gives `add_attachments acme/TF-7: content → # Spec, filename → spec.md`.
  - **`args_test.go`**:
    - `TestClaudeArgs_ToolSets` gains an `author` case. Its `--allowedTools` is `reads + ",mcp__weaver__read_attachments"`, and with Context7, that plus `context7`.
    - `TestMCPConfigJSON_ToolSet`'s loop covers `author`.
  - **`TestAssistantAgentOptions`**: it expects the three set names.
  - **E2E, in `assistant-agents-dock.spec.ts`**: add `an agent on the author set starts its process on author, with the approval rules`. Copy it from `an agent made through the admin API gets its own chat on an item…`:
    - Use key `author-${Date.now()}`, `name: 'Author'` and `tool_set: 'author'`.
    - After a sent `hello`: `turn.toolset === 'author'`, `turn.started`, and `system_prompt` contains `You are Author,` and `approval card`, but not `The delete tool asks every time`.
    - Delete the agent in `finally`.

- [ ] **Step 2: Run them and see them fail**

Run: `loom job run --mem 3 -d "author set tests" -- nix develop -c sh -c 'cd mcp && go test -race -run "TestNewServer_Author|TestResolveToolSet" ./... ; cd ../api && go test -race ./internal/assistant/... -run "TestToolSet|TestDecideUnattended|TestToolTargets|TestSummarize"'`
Expected: FAIL. The author set is unknown, and the API names `ToolSetAuthor`, which doesn't exist yet.

- [ ] **Step 3: Implement**
  - **`toolset.json`**: add `"author"` to the `sets` of the eleven read tools of `reader`, and of `add_comments`, `add_attachments` and `read_attachments`.
  - **`toolset.go`**:
    - `setAuthor = "author" // writing agents of Weaver's assistant runner: the reader's tools, comments and attachments`.
    - Add it to `toolSets`, and change `runnerSets` to `var runnerSets = []string{setAssistant, setReader, setAuthor}`. It must stay one line, because `TestToolSets_AreTheMCPRunnerSets` reads it.
  - **`toolsets.go`**:
    - `ToolSetAuthor = "author"`.
    - A third entry: `{Name: ToolSetAuthor, Tools: slices.Concat(readTools, []Tool{{"read_attachments", ToolRead}, {"add_comments", ToolWrite}, {"add_attachments", ToolWrite}})}`.
    - Update the `ToolSets` doc comment to name the three sets.
  - **`unattended.go`**:
    - Add `"add_attachments": unattendedAllowed`, with the comment `adds a file; sets no status, assignee or due date`.
    - The map's doc comment says it classifies every write or delete tool of every runner set.
  - **`summary.go`**: in `toolTargets`, add `"add_attachments"` and `"read_attachments"`, each `{{key: "attachments", one: "attachment", many: "attachments"}}`.
  - **The stub**: `tool_sets: ['assistant', 'reader', 'author']`.
  - **Not changed**: `TestPromptTools_FrameNamesOnlyItsSetsTools` already renders the frame for every set, and the goldens must not change.

- [ ] **Step 4: Run the Go tests**

Run: `loom job run --mem 3 -d "mcp + assistant + service tests" -- nix develop -c sh -c 'cd mcp && go test -race ./... && cd ../api && go test -race ./internal/assistant/... ./internal/service/ ./internal/handler/'`
Expected: PASS. The prompt goldens are unchanged, and `TestToolSet_AssistantNoAskIsTodaysAllowList` passes.

- [ ] **Step 5: Run the E2E spec in Docker**, by `docs/claude/e2e-one-spec-docker.md`. Write the guide's procedure as a script outside the worktree (`/tmp/adevt876-e2e.sh`, starting `#!/usr/bin/env bash` with `set -euo pipefail`). It uses project `weaver-e2e-adevt876` and the auth directory `/tmp/e2e-auth-adevt876`, and it runs:
  - `$C build`, then `$C up -d --wait`, with the guide's service list;
  - `$R --project=setup`;
  - `$R --project=admin-assistant-agents-dock --no-deps --workers=2 tests/admin/assistant-agents-dock.spec.ts`;
  - `$C down -v --rmi local --remove-orphans`, in a `trap … EXIT`.

Run: `loom job run --mem 4 -d "e2e assistant-agents-dock" -- /tmp/adevt876-e2e.sh`
Expected: every test of the spec passes, the new one included.

- [ ] **Step 6: Commit**

```bash
git add mcp/toolset.json mcp/toolset.go mcp/server_test.go mcp/foundation_test.go api/internal/assistant/toolsets.go api/internal/assistant/toolsets_test.go api/internal/assistant/unattended.go api/internal/assistant/unattended_test.go api/internal/assistant/runner/summary.go api/internal/assistant/runner/summary_test.go api/internal/assistant/runner/args_test.go api/internal/service/assistant_agent_test.go test/e2e/stubs/assistant/server.mjs test/e2e/tests/admin/assistant-agents-dock.spec.ts
git commit -m "[ADEVT-876] The author tool set: the reader's tools, comments and the inline attachment tools"
```

### Task 4: Docs

**Files:**
- Modify: `mcp/CLAUDE.md`, `api/CLAUDE.md`, `docs/claude/assistant-unattended-runs.md`, `docs/claude/adding-an-mcp-tool.md`, `docs/claude/assistant-agents.md`, `docs/ARCHITECTURE.md` (the tool-set table near line 1979), `docs/specs/remote_mcp.md` (the "Tool surface in remote mode" table)
- Modify: `docs/superpowers/specs/2026-12-14-agent-attachment-tools-design.md` (`status: implemented`)

- [ ] **Step 1: Edit**
  - **`mcp/CLAUDE.md`**:
    - The fact line lists the sets `full`, `assistant`, `agent`, `reader` and `author`.
    - The no-local-tools rule names `ToolSets`' `assistant`, `reader`, `author`.
    - The renamed test is named where `TestDecideUnattended_ClassifiesEveryAssistantWriteTool` was.
  - **`api/CLAUDE.md`**: the `DecideUnattended` rule says "each new runner-set write/delete tool", and names the renamed test.
  - **`docs/claude/assistant-unattended-runs.md`**: the renamed test.
  - **`adding-an-mcp-tool.md`**: step 6's runner sets are `assistant`, `reader`, `author`.
  - **`assistant-agents.md`**: "Adding a tool set" step 5 adds `TestDecideUnattended_ClassifiesEveryRunnerWriteTool` and `TestToolTargets_NameRunnerTools`.
  - **`ARCHITECTURE.md`**: add a row, `` | `author` | the assistant runner, for agents that write documents (the Designer, the Planner) | the reader's tools, `add_comments`, `add_attachments`, `read_attachments` | ``.
  - **`remote_mcp.md`**: add one line: serve mode can register `add_attachments` and `read_attachments`, which already take and return content inline, in place of the file-path tools.

- [ ] **Step 2: Lint the docs**

Run: `loom job run --mem 3 -d "lint-docs" -- nix develop -c make lint-docs`
Expected: PASS. No test name or path fails to resolve.

- [ ] **Step 3: Commit**

```bash
git add mcp/CLAUDE.md api/CLAUDE.md docs/claude/assistant-unattended-runs.md docs/claude/adding-an-mcp-tool.md docs/claude/assistant-agents.md docs/ARCHITECTURE.md docs/specs/remote_mcp.md docs/superpowers/specs/2026-12-14-agent-attachment-tools-design.md
git commit -m "[ADEVT-876] Docs: the author set and the inline attachment tools"
```

## Final verification

- [ ] **`make test`**:

  ```
  loom job run --mem 4 -d "make test" -- env GOFLAGS=-p=2 nix develop -c make test
  ```

  Expected: exit 0.

- [ ] **`make test-e2e`**:

  ```
  loom job run --lock weaver-e2e --mem 4 -d "make test-e2e" -- nix develop -c make test-e2e
  ```

  Expected: no failures; flaky retries are listed by name.

- [ ] **The real check** (done-when). Build `mcp/` and run the binary with `WEAVER_TOOLSET=author` against a real API, over stdio JSON-RPC:
  - `tools/list` names exactly the 14 tools of Task 3.
  - `add_attachments` uploads a markdown file of a few hundred lines, given as `content`.
  - `read_attachments` reads it back across pages, and the text, with line numbers removed, equals the original byte for byte.

  The API is a worktree dev stack (`docs/claude/worktree-dev-stack.md`), or, with Aidan's OK, the live Weaver on ADEVT-876 itself. A real runner turn on an `author` agent waits until the branch is deployed, because the live runner is on `main`.
