# Assistant label management Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let Weaver's assistant create, edit and delete labels at the global, namespace, project and repository scopes, behind approval cards.

**Architecture:** A new MCP write tool `save_labels` (create or edit, per entry) and a new `label` kind on the existing `delete` tool. Both call the label API that already exists: `POST <scope>/labels`, `PATCH /api/v1/labels/{id}` and `DELETE /api/v1/labels/{id}`. The server's `LabelService.check` already enforces the UI's permissions, so the tools only map a 403 to a sentence naming who may do it. The runner's tool set, its summary line, the unattended rule and the web approval card each learn the new tool.

**Tech Stack:** Go (the `mcp/` module, `mcp-go`), Go (`api/internal/assistant`), TypeScript (Vitest, `web/src/utils`), Playwright (E2E stub in Node).

**Spec:** `docs/superpowers/specs/2026-12-14-assistant-label-management-design.md`

## Global Constraints

- **Edit only under** `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-703-let-the-assistant-c_18f11b1e8eb038c1`. Never edit the main checkout.
- **Commits:**
  - Prefix every message with `[ADEVT-703]`.
  - Never add a `Co-Authored-By` trailer. The commit-msg hook that rejects it isn't installed in loom worktrees, so nothing will stop you.
  - Stage and commit by path (`git add <paths>`, `git commit -- <paths>`), never `git add -A`, `git add .` or `git commit -a`.
- **Toolchain:** mise isn't installed on this machine. Run Go, npm and make through `nix develop -c …`; the flake is at the repo root, and nix finds it from any subdirectory.
- **Heavy commands go through loom:**
  - Compiles, tests, lint and typecheck run as `loom job run -d "<what>" --mem 3 -- <cmd>`, in the foreground. Never background a job.
  - E2E jobs add `--mem 4`. A full `make test-e2e` also needs `--lock weaver-e2e`.
- **Tool facts (`mcp/toolset.json`):** `save_labels` has kind `write` and sets `["full", "assistant"]`. It stays out of the `agent` set, and unattended runs refuse it.
- **Wire shapes:**
  - A label is `labelResponse` (`api/internal/handler/label.go`): `id`, `name`, `color`, `description`, `scope`, `namespace`, `project_key`, `repository_id`, `repository_name`, `item_count`, `can_manage`.
  - Create answers 201 with the label, edit answers 200 with the label, delete answers 204.
- **Collection routes by scope:**
  - global: `/api/v1/admin/labels`
  - namespace: `/api/v1/namespaces/{slug}/labels`
  - project: `/api/v1/{ns}/projects/{KEY}/labels`
  - repository: `/api/v1/namespaces/{slug}/repositories/{repoId}/labels`
- **Inherited labels:** a scope's `GET` also lists the labels it inherits. A label belongs to the scope only when its `scope` field equals that scope's name.
- **Card targets:** an approval card row is named `global · <label>` for a global label, otherwise `<scope key> <value> · <label>` (e.g. `project ADEVT · bug`).

## Review Focus

1. **Edit by name, ignoring case:** an entry with `label: "SIZE/xs"` should edit the existing `size/XS`. The pinning test is in Task 1.
2. **Create, then edit, in one call:** entry 1 creates `size/XS` and entry 2 edits it. The second entry must find the label the first one made, so the scope's cached listing has to refresh on a miss. Task 1.
3. **Repository given by ID:** the label route still needs the repository's namespace slug, which only the repository listing gives. A UUID mustn't skip that listing the way `resolveRepository` does. Task 1.
4. **An inherited label at a scope:** `{project: TF, label: bug}` where `bug` is global must fail and send no `PATCH` or `DELETE`. Tasks 1 and 2.
5. **An edit with nothing to change** (`label` alone) is refused before any request. A create without `color` is refused the same way. Task 1.

---

### Task 1: `save_labels` MCP tool

**Files:**
- Create: `mcp/labels.go` (scope resolution and label lookup, shared with Task 2)
- Create: `mcp/tool_save_labels.go`
- Create: `mcp/tool_save_labels_test.go`
- Modify: `mcp/client.go`. In `Label` (around line 771) add `ItemCount int \`json:"item_count"\``. In `SourceRepo` (around line 666) add `NamespaceSlug string \`json:"namespace_slug,omitempty"\``; `GET /api/v1/repositories` sends it (`globalRepositoryResponse`, `api/internal/handler/global.go`). Add the three client methods below.
- Modify: `mcp/toolset.json` (a `save_labels` row after `save_transition_actions`).
- Modify: `mcp/main.go` (`toolImpls`: `"save_labels": {saveLabelsTool, handleSaveLabels}`).
- Modify: `mcp/server_test.go` (`maxDefinitionBytes`, step 6).
- Modify: `README.md` (lines 84 and 138: 25 tools → 26; add "labels" to the list on line 138).

**Interfaces:**
- Produces, in `mcp/labels.go`:
  - `var labelScopeKeys = []string{"namespace", "project", "repository"}`
  - `type labelScope struct { Scope, Name, Path, Who string }`. `Scope` is `global`, `namespace`, `project` or `repository`. `Name` is what success lines say: `global`, `namespace <slug>`, `project <showProject(c, p)>` or `repository <repo label>`. `Path` is the collection route. `Who` is the permission sentence below.
  - `func pickLabelScope(entry map[string]string) (key, ref string, err error)` returns `("", "")` for global and an error when two scope keys are present: `give at most one of namespace, project, repository`.
  - `func describeLabel(key, ref, label string) string`: failure lines name an entry from its raw fields, `global label <label>` or `<key> <ref> label <label>`.
  - `func resolveLabelScope(c *Client, key, ref string) (labelScope, error)`. A project comes from `resolveProject`. A repository comes from `resolveLabelRepository`, which matches by name, full name or ID over `ListAllRepositories()` (cached through `lookup`, even when given a UUID) and takes the slug from `SourceRepo.NamespaceSlug`. A namespace slug goes through `normalizeNamespace`.
  - `func resolveOwnLabel(c *Client, s labelScope, ref string) (Label, error)`. It lists `s.Path`, keeps only labels whose `Scope == s.Scope`, and matches `ref` as an ID or a case-insensitive name with `pickNamed`. The listing is cached with `lookup("labels|"+s.Path, …)` and refetched once on a miss, as `resolveNamed` does. When nothing matches, the error is `no label "<ref>" of <s.Name>`.
  - `func labelPermission(s labelScope, err error) error`. When `err` contains `HTTP 403` it returns `fmt.Errorf("%s: %w", s.Who, err)`; otherwise `err` unchanged. The `Who` sentences, exactly:
    - global: `global labels need a system admin`
    - namespace: `labels of namespace <slug> need its owner or admin`
    - project: `labels of project <key> need its owner or admin`
    - repository: `labels of repository <name> need an owner or admin of its namespace`
- Produces, in `mcp/client.go`:
  - `func (c *Client) ListScopeLabels(path string) ([]Label, error)`
  - `func (c *Client) CreateLabel(path, name, color, description string) (*Label, error)`, which posts `{name, color, description}`.
  - `func (c *Client) UpdateLabel(id string, patch map[string]string) (*Label, error)`, which sends `PATCH /api/v1/labels/{id}` with exactly `patch`'s keys.
  - `func (c *Client) DeleteLabel(id string) error`, for Task 2.
- Produces, in `mcp/tool_save_labels.go`: `func saveLabelsTool(string) mcp.Tool` and `func handleSaveLabels(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error)`.

- [ ] **Step 1: Write the failing tests** in `mcp/tool_save_labels_test.go`, with `newFakeAPI` and `runTool`. Copy the fake label replies from `labelResponse` and name it in a comment. Never call `t.Parallel()`.
  - **`TestSaveLabels_CreatesAtEachScope`** is a table over the four scopes. Each entry has `name: "size/XS"`, `color: "#22c55e"`, `description: "One file"`, plus its scope field:
    - none → `POST /api/v1/admin/labels`
    - `namespace: "acme"` → `POST /api/v1/namespaces/acme/labels`
    - `project: "TF"` (`api.projects("default/TF")`) → `POST /api/v1/default/projects/TF/labels`
    - `repository: "weaver"` (`GET /api/v1/repositories` returns `{id: "<uuid>", name: "weaver", namespace_slug: "acme"}`) → `POST /api/v1/namespaces/acme/repositories/<uuid>/labels`

    Each case asserts the body is `{name, color, description}`, `Done: 1 of 1`, and the line `- created <Name> label size/XS (id l1)`, where `<Name>` is `global`, `namespace acme`, `project TF` or `repository weaver`.
  - **`TestSaveLabels_EditSendsOnlyGivenFields`:** `{label: "bug", project: "TF", color: "#112233"}` lists `GET /api/v1/default/projects/TF/labels`, which returns `{id: "l2", name: "bug", scope: "project"}`. It sends `PATCH /api/v1/labels/l2` with body exactly `{"color":"#112233"}`, and the line is `- updated project TF label bug (id l2): color → #112233`. A second case, `{label: "bug", project: "TF", description: ""}`, sends `{"description":""}` with the line ending `: description cleared`.
  - **`TestSaveLabels_EditMatchesOnlyTheScopesOwnLabels`:** the project's list returns only `{id: "g1", name: "bug", scope: "global"}`. The call is an error containing `no label "bug" of project TF`, and `api.sent("PATCH ")` is empty.
  - **`TestSaveLabels_EditByNameIgnoresCase`:** `{label: "SIZE/xs", color: "#000000"}` at global, against a list holding `size/XS` (id `g1`), sends `PATCH /api/v1/labels/g1`.
  - **`TestSaveLabels_EditFindsALabelCreatedEarlierInTheCall`:** entry 1 creates `size/XS` at global and entry 2 is `{label: "size/XS", color: "#84cc16"}`. The fake's `GET /api/v1/admin/labels` returns `[]` until the `POST` has been served, then `[{id: "g9", name: "size/XS", scope: "global"}]`. Expect `Done: 2 of 2` and `PATCH /api/v1/labels/g9`.
  - **`TestSaveLabels_RepositoryByIDUsesItsNamespace`:** `repository: "<uuid>"` still reads `GET /api/v1/repositories` and posts to `/api/v1/namespaces/acme/repositories/<uuid>/labels`.
  - **`TestSaveLabels_RefusesBadBatchesBeforeAnyRequest`:** each case is an error and `api.requests()` stays empty:
    - `labels: []`
    - 201 entries
    - `{namespace: "acme", project: "TF", name: "x", color: "#000000"}`
    - `{name: "x"}`, with no color
    - `{label: "bug"}`, with nothing to change

    The messages are `labels[0]: give at most one of namespace, project, repository`, `labels[0]: a new label needs name and color` and `labels[0]: nothing to change; give name, color or description`.
  - **`TestSaveLabels_OneFailureDoesNotStopTheRest`:** entry 1 is a global create; `POST /api/v1/admin/labels` fails 403 (`api.fails`). Entry 2 is a project create that succeeds. Expect `Done: 1 of 2`, a line `- FAILED global label size/XS: global labels need a system admin: …`, and a success line for entry 2.
  - **`TestSaveLabels_ForbiddenSaysWhoMay`:** a table of a 403 on each scope's `POST`. Each case's text contains that scope's `Who` sentence.
- [ ] **Step 2: Run them and see them fail.** Run `cd mcp && loom job run -d "ADEVT-703 save_labels red" --mem 3 -- nix develop -c go test -run 'TestSaveLabels' .`. Expected: a build failure, because `handleSaveLabels` is undefined.
- [ ] **Step 3: Implement.**
  - Add the `toolset.json` row, the `toolImpls` entry, the client methods, `mcp/labels.go` and `mcp/tool_save_labels.go`.
  - Bind each entry into a struct with `*string` fields for `name`, `color` and `description`, so `""` and absent stay distinct.
  - Validate every entry before `apiClient()`.
  - Then, per entry in order: `resolveLabelScope`; then `CreateLabel`, or `resolveOwnLabel` + `UpdateLabel`; wrap errors in `labelPermission`; report through `report`.
  - An edit line lists its changes in the order name, color, description: `name → X`, `color → X`, `description → <oneLine(X)>` or `description cleared`.
  - Call `resetLookups()` when `rep.done > 0`.
  - The definition (no annotations):

    ```go
    rawTool("save_labels",
    	`Create or edit labels. An entry without label creates one (name and color #rrggbb required); with label (its name or ID) it edits that label, changing only the fields given ("" clears description). Scope: at most one of namespace, project, repository; none is global (system admins only). Runs in order; a failure does not stop the rest and nothing is rolled back.`,
    	`{"type":"object","required":["labels"],"properties":{"labels":{"type":"array","items":{"type":"object","properties":{
    "label":{"type":"string","description":"Label to edit: name or ID"},
    "name":{"type":"string"},"color":{"type":"string"},"description":{"type":"string"},
    "namespace":{"type":"string","description":"Slug"},
    "project":{"type":"string","description":"KEY or namespace/KEY"},
    "repository":{"type":"string","description":"Name or ID"}}}}}}`)
    ```
- [ ] **Step 4: Run the MCP module's tests.** Run `cd mcp && loom job run -d "ADEVT-703 mcp tests" --mem 3 -- nix develop -c go test ./... -race`. Expected: all pass except `TestToolDefinitions_FitTheSizeTarget`, which reports the new byte total.
- [ ] **Step 5: Raise the budget.**
  - Set `maxDefinitionBytes` to the reported `full` total plus Task 2's allowance (300), rounded up to the next 100. The result must be at most 27,800.
  - If it would be more, shorten the `save_labels` description first.
  - Add one sentence to the constant's comment: `The label tools of ADEVT-703 (save_labels, delete's label kind) raised it.`
  - Rerun step 4. Expected: PASS.
- [ ] **Step 6: Update the README** counts and tool list (Files above).
- [ ] **Step 7: Commit.**

  ```bash
  git add mcp/labels.go mcp/tool_save_labels.go mcp/tool_save_labels_test.go mcp/client.go mcp/toolset.json mcp/main.go mcp/server_test.go README.md
  git commit -m "[ADEVT-703] MCP: save_labels creates and edits labels at every scope" -- mcp/labels.go mcp/tool_save_labels.go mcp/tool_save_labels_test.go mcp/client.go mcp/toolset.json mcp/main.go mcp/server_test.go README.md
  ```

  `TestToolSets_MatchTheMCPSets` (`api/`) and `web/src/utils/assistantToolset.test.ts` fail until Tasks 3 and 4. That's expected.

### Task 2: `delete` kind `label`

**Files:**
- Modify: `mcp/tool_delete.go`. Change the kind enum, `deleteKindList`, the description, the schema properties (add `label`, `namespace`, `repository`), `deleteFields`, `deleteTarget`, `describeDeleteTarget` and `deleteOne`.
- Modify: `mcp/tool_delete_test.go`
- Modify: `RELEASE_NOTES.md` (one bullet under `# Unreleased` → `## New Features` for the whole feature)

**Interfaces:**
- Consumes from Task 1: `labelScopeKeys`, `pickLabelScope`, `describeLabel`, `resolveLabelScope`, `resolveOwnLabel`, `labelPermission`, `(*Client).DeleteLabel`, `Label.ItemCount`.
- Produces: kind `label`. A target is `{label}` plus at most one of `namespace`, `project` and `repository`.

- [ ] **Step 1: Write the failing tests** in `mcp/tool_delete_test.go`.
  - **`TestDelete_LabelAtEachScope`:** a table over the four scopes, using the same list routes as Task 1. The list returns `{id: "l1", name: "size/XS", scope: <scope>, item_count: 12}`. Each case sends only `DELETE /api/v1/labels/l1` (answer 204 with `answerNoContent`) and gives the line `- deleted <Name> label size/XS (id l1), removed from 12 items`. One case has `item_count: 1` and expects `removed from 1 item`.
  - **`TestDelete_LabelInheritedIsNotDeleted`:** the project's list returns only a `scope: "global"` label named `bug`. The call is an error containing `no label "bug" of project TF`, and `api.sent("DELETE ")` is empty.
  - **`TestDelete_LabelTargetShape`:** each case is an error with no requests sent:
    - `{project: "TF"}`, missing `label`
    - `{label: "x", namespace: "acme", project: "TF"}`
    - `{label: "x", item: "TF-1"}`

    The messages start with `targets[0]: a label target is {label}, with namespace, project or repository unless global`.
- [ ] **Step 2: Run them and see them fail.** Run `cd mcp && loom job run -d "ADEVT-703 delete label red" --mem 3 -- nix develop -c go test -run 'TestDelete_Label' .`. Expected: FAIL, kind `label` is not one of the list.
- [ ] **Step 3: Implement.**
  - `deleteTarget` takes the `label` kind's scope keys as optional and still rejects any other key.
  - `deleteOne` for `label` runs `resolveLabelScope` → `resolveOwnLabel` → `DeleteLabel`, wrapped in `labelPermission`. `describeDeleteTarget` uses `describeLabel`.
  - Description addition, verbatim: `label {label} with namespace, project or repository unless global (it comes off every item)`.
- [ ] **Step 4: Run the module's tests.** Run `cd mcp && loom job run -d "ADEVT-703 mcp tests" --mem 3 -- nix develop -c go test ./... -race`. Expected: PASS, including `TestToolDefinitions_FitTheSizeTarget` within Task 1's budget. If it fails, shorten the new text rather than raise the budget again.
- [ ] **Step 5: Write the release note.** One bullet: the assistant and the MCP server can create, edit and delete labels at the global, namespace, project and repository scopes with `save_labels` and `delete` (kind `label`). Global labels need a system admin; the other scopes need the same roles as the UI. Every change shows an approval card, and a delete asks every time. Deleting a label removes it from every item, as the UI does. Loom agents and unattended runs can't manage labels. No API change.
- [ ] **Step 6: Commit.**

  ```bash
  git add mcp/tool_delete.go mcp/tool_delete_test.go RELEASE_NOTES.md
  git commit -m "[ADEVT-703] MCP: delete takes kind label" -- mcp/tool_delete.go mcp/tool_delete_test.go RELEASE_NOTES.md
  ```

### Task 3: Runner tool set, summary line and unattended rule

**Files:**
- Modify: `api/internal/assistant/toolsets.go`. Add `{"save_labels", ToolWrite}` to the assistant set, after `save_transition_actions`.
- Modify: `api/internal/assistant/runner/summary.go`. In `toolTargets`, add `"save_labels": {{key: "labels", one: "label", many: "labels"}}`. In `countParts`, add `"label"` and `"namespace"` to the list that starts `"comment_id", "entry_id", …`.
- Modify: `api/internal/assistant/runner/summary_test.go`
- Modify: `api/internal/assistant/unattended.go` (`unattendedTools`: `"save_labels": unattendedRefused`)
- Modify: `api/internal/assistant/unattended_test.go` (line 126: add `"save_labels"` to the list in `TestDecideUnattended_OtherToolsRefused`)
- Modify: `docs/ARCHITECTURE.md`:
  - line ~1229: add `save_labels` to the refused list
  - line ~1696: add `save_labels` beside the `save_transition_actions` paragraph, and the `label` kind of `delete`
  - line ~1922: add `save_labels` to the agent set's "no …" list

**Interfaces:**
- Consumes: the `mcp/toolset.json` row from Task 1.

- [ ] **Step 1: Write the failing tests.** Add these cases to `TestSummarize`:

  ```go
  {"save_labels", `{"labels":[{"name":"size/XS","color":"#22c55e"}]}`, "save_labels: color → #22c55e, name → size/XS"},
  {"save_labels", `{"labels":[{"project":"TF","label":"bug","color":"#112233"}]}`, "save_labels TF: color → #112233, label → bug"},
  {"save_labels", `{"labels":[{"name":"size/XS","color":"#22c55e","description":"One file, a few lines"},{"label":"size/S","color":"#84cc16"}]}`, "save_labels: 2 labels, color, description, name"},
  {"delete", `{"kind":"label","targets":[{"label":"size/XL"}]}`, "delete label: label → size/XL"},
  {"delete", `{"kind":"label","targets":[{"label":"size/XL"},{"label":"bug","namespace":"acme"}]}`, "delete label: 2 targets"},
  ```

  Then add `"save_labels"` to `TestDecideUnattended_OtherToolsRefused`'s list.
- [ ] **Step 2: Run them and see them fail.** Run `cd api && loom job run -d "ADEVT-703 assistant red" --mem 3 -- nix develop -c go test ./internal/assistant/... -race`. Expected: FAIL in `TestSummarize`, `TestToolSets_MatchTheMCPSets` and `TestDecideUnattended_ClassifiesEveryAssistantWriteTool`.
- [ ] **Step 3: Implement** the edits in Files above.
- [ ] **Step 4: Run the tests.** Same command as step 2. Expected: PASS.
- [ ] **Step 5: Update the three `docs/ARCHITECTURE.md` places.**
- [ ] **Step 6: Commit.**

  ```bash
  git add api/internal/assistant/toolsets.go api/internal/assistant/runner/summary.go api/internal/assistant/runner/summary_test.go api/internal/assistant/unattended.go api/internal/assistant/unattended_test.go docs/ARCHITECTURE.md
  git commit -m "[ADEVT-703] Runner: save_labels in the assistant set, summarised, refused unattended" -- api/internal/assistant/toolsets.go api/internal/assistant/runner/summary.go api/internal/assistant/runner/summary_test.go api/internal/assistant/unattended.go api/internal/assistant/unattended_test.go docs/ARCHITECTURE.md
  ```

### Task 4: Approval card rows

**Files:**
- Modify: `web/src/utils/approvalBatch.ts`:
  - `BATCH_TOOLS` gains `'save_labels'`; `PARSERS` gains `save_labels: saveLabels`.
  - `deleteRows` handles kind `label`.
  - Add a helper `labelTarget(el: Rec): string | null` shared by both parsers.
- Modify: `web/src/utils/approvalBatch.test.ts`
- Modify: `docs/ARCHITECTURE.md` (line ~1169: the card list names `save_labels`)

**Interfaces:**
- Consumes: the tool and input shapes from Tasks 1 and 2.
- Produces: rows with marks `new`, `edit` and `delete` only. Those marks are already translated (`assistant.batch.mark.*`), so no locale changes are needed.

- [ ] **Step 1: Write the failing tests** in `approvalBatch.test.ts`.
  - **`describe('save_labels')`, test 1:** `it('marks new labels and edits, each named by scope and label', …)`. Input:

    ```ts
    { labels: [
      { name: 'size/XS', color: '#22c55e', description: 'One file' },
      { project: 'TF', label: 'bug', color: '#112233' },
      { namespace: 'acme', label: 'old', name: 'new', description: '' },
      { repository: 'weaver', name: 'r', color: '#000000' },
    ] }
    ```

    Expected rows:
    1. `{ marks: ['new'], tone: 'add', target: 'global · size/XS', fields: [color '#22c55e' (text), description 'One file' (text)] }`
    2. `{ marks: ['edit'], tone: 'change', target: 'project TF · bug', fields: [color '#112233'] }`
    3. `{ marks: ['edit'], tone: 'change', target: 'namespace acme · old', fields: [name 'new', description { kind: 'cleared' }] }`
    4. `{ marks: ['new'], tone: 'add', target: 'repository weaver · r', fields: [color '#000000'] }`

    `head` is `[]`.
  - **`describe('save_labels')`, test 2:** `it('returns null for two scopes, a new label without a name, a non-string label, or no labels', …)`. Inputs:
    - `{labels: [{namespace: 'a', project: 'B', name: 'x'}]}`
    - `{labels: [{color: '#000000'}]}`
    - `{labels: [{label: 7}]}`
    - `{labels: []}`
    - `{}`
  - **`describe('delete kind label')`:**
    - `{kind: 'label', targets: [{label: 'size/XL'}, {label: 'bug', project: 'TF'}]}` → rows targeted `global · size/XL` and `project TF · bug`, each with marks `['delete']`, tone `'remove'` and fields `[]`; head `[{ name: 'kind', value: text 'label' }]`.
    - null for `{kind: 'label', targets: [{project: 'TF'}]}` and for `{kind: 'label', targets: [{label: 'x', namespace: 'a', repository: 'b'}]}`.
- [ ] **Step 2: Run them and see them fail.** Run `cd web && loom job run -d "ADEVT-703 card red" --mem 3 -- nix develop -c npx vitest run src/utils/approvalBatch.test.ts src/utils/assistantToolset.test.ts`. Expected: FAIL.
- [ ] **Step 3: Implement.**
  - `labelTarget` returns null when more than one of `namespace`, `project` and `repository` is present, or when a present one isn't `isName`.
  - A new row's fields: `fieldsOf(el, ['name', 'namespace', 'project', 'repository'], ['color', 'description'])`.
  - An edit row's fields: `fieldsOf(el, ['label', 'namespace', 'project', 'repository'], ['name', 'color', 'description'])`.
  - An entry is an edit when `'label' in el`, and then needs `isName(el.label)`. Otherwise it needs `isName(el.name)`.
- [ ] **Step 4: Run tests, lint and typecheck.** Run `cd web && loom job run -d "ADEVT-703 web checks" --mem 3 -- nix develop -c sh -c 'npx vitest run src/utils && npm run lint && npm run typecheck'`. Expected: PASS.
- [ ] **Step 5: Update `docs/ARCHITECTURE.md`** line ~1169.
- [ ] **Step 6: Commit.**

  ```bash
  git add web/src/utils/approvalBatch.ts web/src/utils/approvalBatch.test.ts docs/ARCHITECTURE.md
  git commit -m "[ADEVT-703] Web: approval card rows for save_labels and delete kind label" -- web/src/utils/approvalBatch.ts web/src/utils/approvalBatch.test.ts docs/ARCHITECTURE.md
  ```

### Task 5: E2E: the label cards in the assistant panel

**Files:**
- Modify: `test/e2e/stubs/assistant/server.mjs`. Add two scripts and document them in the header comment.
- Modify: `test/e2e/tests/admin/assistant.spec.ts`. Add one test, modelled on `chat on a work item: the agent gets the page and acts as the admin after approval`.

**Interfaces:**
- Consumes: Task 3's summary strings and Task 4's card rows.
- Stub scripts. Like `close`, they make no API call.
  - A message containing `label set` runs `askApproval(c, proc, 'save_labels', 'save_labels: 2 labels, color, description, name', { labels: [{ name: 'size/XS', color: '#22c55e', description: 'One file, a few lines' }, { label: 'size/S', color: '#84cc16' }] })`. It replies `Saved them.` when allowed and `Left them.` otherwise.
  - A message containing `drop label` runs `askApproval(c, proc, 'delete', 'delete label: label → size/XL', { kind: 'label', targets: [{ label: 'size/XL' }] })`. It replies `Deleted it.` when allowed and `Left it.` otherwise.

- [ ] **Step 1: Write the test.** `test('label changes show their card first: save_labels lists each label, a label delete names it', …)`:
  1. Open the panel on any page.
  2. Send `label set`. The approval contains `save_labels: 2 labels, color, description, name` and has 2 `assistant-batch-row`s:
     - row 0 contains `New`, `global · size/XS` and `color: #22c55e`
     - row 1 contains `Edit`, `global · size/S` and `color: #84cc16`
  3. Click `Approve` (exact). `Saved them.` is visible.
  4. Send `drop label`. The approval contains `delete label: label → size/XL` and one row containing `Delete` and `global · size/XL`.
  5. Click `Deny` (exact). `Left it.` is visible.
- [ ] **Step 2: Run it against the old stub and see it fail,** in a per-spec Docker stack as `docs/claude/e2e-one-spec-docker.md` gives it:
  - Use project name `weaver-e2e-adevt703`.
  - The spec is in the `admin` project: `$R --project=setup`, then `$R --project=admin --no-deps tests/admin/assistant.spec.ts --workers=2 -g "label changes"`.
  - Submit through `loom job run --mem 4`.

  Expected: FAIL on the missing approval. The stub is bind-mounted, so after step 3 `$C restart assistant-stub` is enough.
- [ ] **Step 3: Implement the two stub scripts** beside the `close` script.
- [ ] **Step 4: Run it again.** Expected: PASS. Then bring the stack down with `$C down -v --rmi local --remove-orphans`. The `/tb` disk runs near full, so a build failing with no space left is infra, not the change; report it as such.
- [ ] **Step 5: Commit.**

  ```bash
  git add test/e2e/stubs/assistant/server.mjs test/e2e/tests/admin/assistant.spec.ts
  git commit -m "[ADEVT-703] E2E: label approval cards in the assistant panel" -- test/e2e/stubs/assistant/server.mjs test/e2e/tests/admin/assistant.spec.ts
  ```

### Final gates

- [ ] Run `GOFLAGS=-p=2 loom job run -d "ADEVT-703 make test" --mem 4 -- nix develop -c make test`. Expected: PASS, covering `test-api`, `test-mcp`, `test-web`, `lint-docs` and `lint-ci`.
- [ ] Run `loom job run -d "ADEVT-703 e2e" --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e`. Expected: PASS.
- [ ] **Manual check.** No test runs the MCP server against a real API (`docs/claude/adding-an-mcp-tool.md`, "What the gates won't tell you"). With the dev stack running and an admin API key, build `mcp`. Drive `save_labels` (a global create, then an edit) and `delete` kind `label` over stdio, and read each result for blanks.

## Deviation from the spec

The spec says to name `save_labels` in `api/internal/service/assistant_prompt.tmpl`. That prompt lists no tools by name: each tool's own description teaches the model, and the prompt's line on `delete` asking every time already covers label deletes. So this plan leaves the prompt unchanged.
