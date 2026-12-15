# The Designer Agent Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Ship the Designer as a second built-in assistant agent on the `author` tool set, with a new unattended rule `own_item` that lets a run comment on and attach files to its own item only.

**Architecture:** `own_item` is a new case in `assistant.DecideUnattended`, which now takes the run's item (`assistant.RunItem`) beside the rule; the run's mark in `AssistantService` carries that item from `StartRun` and from `ReattachRun`. The Designer is a `BuiltinAgents` entry plus migration 000107, which inserts its row with model `opus` and effort `xhigh`. The web learns the rule's and the reason's names and words; the chat and its screens panel need nothing new.

**Tech Stack:** Go (API), Postgres migrations (golang-migrate), React + i18next (web), Playwright with the assistant stub runner (E2E).

**Spec:** `docs/superpowers/specs/2026-12-15-designer-agent-design.md`

## Global Constraints

- Work only under `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-877-designer-agent-too_18f1629a3baa96fb`; never edit the main checkout.
- Prefix every commit message with `[ADEVT-877]`. Never add a `Co-Authored-By` trailer (the commit-msg hook that rejects it is not installed in loom worktrees). Stage by path; never `git add -A`, `git add .` or `git commit -a`.
- mise is not installed: run Go, make and npm through `nix develop -c …`.
- Heavy commands (builds, tests, lints that compile) go through loom's queue in the foreground: `loom job run -d "<what>" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/assistant/... -race'`. Go package tests `--mem 3`; `make test` `--mem 4` with `GOFLAGS=-p=2`; E2E `--lock weaver-e2e --mem 4`.
- Built-in Designer: key `designer`, name `Designer`, description `Turns a work item into an approved spec`, icon `pen-tool`, tool set `author`, rule `own_item`; row model `opus`, effort `xhigh`.
- Rule name `own_item` (`UnattendedOwnItem`); refusal reason `other_item` (`RunRefusedOtherItem`), params `tool` and `item`.
- The Assistant must not change: tools, approvals, rule, model, instructions.

## Review Focus

1. **A reference to the run's item written another way** (`adevt-877`, ` ADEVT-877 `, `default/ADEVT-877`, `d/ADEVT-877` for an item in the default namespace): allowed, as the MCP server resolves them to the same item. Pinned in Task 1's `TestRunItem_Matches`.
2. **A batch that mixes the run's item and another item**: the whole call is refused with `other_item`; nothing is written. Pinned in Task 1's table.
3. **A duplicate key in another case** (`"Item"` beside `"item"`, `"Comments"` beside `"comments"`): refused as `unknown_field`, as Go's JSON decoding binds a key in any case. Pinned in Task 1's table.
4. **A run reattached after an API restart**: it still allows its own item and refuses others; if the item lookup fails it refuses every write rather than allowing any. Pinned in Task 2.
5. **An install where a custom agent already holds the key `designer`**: the migration renames it and keeps its chats; the up never fails. Pinned in Task 3's `TestDB_DesignerAgentMigration`.

---

### Task 1: The `own_item` rule

**Files:**
- Modify: `api/internal/assistant/agents.go` (rule constant and list)
- Modify: `api/internal/assistant/unattended.go`
- Create: `api/internal/assistant/run_item.go`
- Test: `api/internal/assistant/unattended_test.go`, `api/internal/assistant/agents_test.go`, `api/internal/assistant/run_item_test.go` (new)
- Modify (compile only): `api/internal/service/assistant.go:2158`
- Docs: `docs/claude/assistant-unattended-runs.md`, `docs/ARCHITECTURE.md` ("Unattended runs" bullet)

**Interfaces:**
- Produces:
  - `const UnattendedOwnItem = "own_item"`; `UnattendedRules = []string{UnattendedOff, UnattendedReadOnly, UnattendedStandard, UnattendedOwnItem}`
  - `const RunRefusedOtherItem = "other_item"` (params `tool`, `item`)
  - `type RunItem struct { Namespace, ProjectKey string; Number int }` — Namespace is the slug
  - `func (i RunItem) DisplayID() string` — `KEY-N`
  - `func (i RunItem) Matches(ref string) bool`
  - `func DecideUnattended(rule string, item RunItem, tool string, input json.RawMessage) UnattendedDecision` (the item is a new second parameter; every other rule ignores it)

- [ ] **Step 1: Write the failing tests**

`run_item_test.go`, `TestRunItem_Matches` with `item := RunItem{Namespace: "acme", ProjectKey: "ADEVT", Number: 877}` and `def := RunItem{Namespace: "default", ProjectKey: "ADEVT", Number: 877}`:
- true for `item`: `ADEVT-877`, `adevt-877`, ` ADEVT-877 `, `acme/ADEVT-877`, `acme / ADEVT-877`
- true for `def`: `default/ADEVT-877`, `d/ADEVT-877`, `/ADEVT-877`
- false for `item`: `ADEVT-878`, `ADEVT-0`, `ADEVT-`, `-877`, `ADEVT877`, `other/ADEVT-877`, `ACME/ADEVT-877` (a slug compares exactly), `FOO-877`, `ADEVT-877x`, `""`
- false for `RunItem{}` with `-0` and `""`; `DisplayID()` of `item` is `ADEVT-877`.

`unattended_test.go`, `TestDecideUnattended_OwnItem`, a table run with `DecideUnattended(UnattendedOwnItem, RunItem{Namespace: "acme", ProjectKey: "A", Number: 1}, tool, input)`, each row checking allow, reason, and for refusals that `Message()` ends with the hand-off sentence:
- allowed: `add_comments` `{"comments":[{"item":"A-1","body":"x","internal":true}]}`; `{"comments":[{"item":"acme/A-1","body":"x"}],"edits":[]}`; `{"comments":[]}`; `add_attachments` `{"attachments":[{"item":"A-1","filename":"spec.md","content":"# S","content_type":"text/markdown","comment":"c"}]}`; `{"attachments":[{"item":"A-1","filename":"a.png","content_base64":"AA=="}]}`; `show_screen` with any input, nil included
- `other_item`: comment on `A-2`; a batch of `A-1` and `A-2`; `other/A-1`; attachment on `B-1`; an element with no `item`
- `comment_edit`: `{"edits":[{"item":"A-1","comment_id":"c","body":"x"}]}`
- `unknown_field`: top-level `{"comments":[...],"Comments":[...]}`; element `{"item":"A-1","body":"x","Item":"B-1"}`; attachment element with `"path":"/etc/x"`; `add_attachments` top-level `{"attachments":[...],"item":"A-1"}`
- `input`: `add_comments` with nil, `[]`, `{"comments":"x"}`, `{"comments":[{"item":5,"body":"x"}]}` (item not a string); `add_attachments` `{}` (no list)
- `tool`: `update_items`, `create_items`, `split_item`, `relate_items`, `delete`, `query-docs`

`TestDecideUnattended_OwnItemNamesTheItem`: a refusal for `A-2` has `Params == {"tool":"add_comments","item":"A-1"}` and `Message()` contains `A-1` and `add_comments`.

`TestDecideUnattended_OwnItemClassifiesEveryRunnerWriteTool`: for every write or delete tool of every set in `ToolSets`, the rule gives a decision whose reason is not `RunRefusedTool` only for `add_comments`, `add_attachments` and `show_screen` (call each with `{}`).

In `agents_test.go`, `TestValidUnattendedRule`'s valid list gains `"own_item"`. Every existing `DecideUnattended(rule, tool, input)` call in `unattended_test.go` becomes `DecideUnattended(rule, RunItem{}, tool, input)`; `TestDecideUnattended_UnknownRuleRefusesEverything` keeps `"designer"` among the unknown rules.

- [ ] **Step 2: Run them and see them fail**

Run: `loom job run -d "ADEVT-877 assistant tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/assistant/ -race'`
Expected: FAIL to compile (`RunItem`, `UnattendedOwnItem` undefined).

- [ ] **Step 3: Implement**

- `run_item.go`: `RunItem`, `DisplayID`, `Matches`. `Matches` parses like `mcp/refs.go`: trim; split at the first `/` into a namespace (trimmed; `""`, `d` and `default` normalize to `default`) and the rest (trimmed); split the rest at its last `-`; reject an empty key or number; `strconv.Atoi` the number, above zero. True when `i.ProjectKey != ""`, the key equals `i.ProjectKey` ignoring case, the number is `i.Number`, and a given namespace equals `i.Namespace` normalized the same way, compared exactly.
- `agents.go`: the constant, the list.
- `unattended.go`: the reason constant with its comment; `DecideUnattended` gains `item RunItem` and a `case UnattendedOwnItem: return decideOwnItem(item, tool, input)`; update its doc comment. `decideOwnItem`: `show_screen` allowed; `add_comments` and `add_attachments` inspected; every other tool `tool`. Inspection: input must be a JSON object (else `input`); only the top-level keys `comments`/`edits` (comments) or `attachments` (attachments), else `unknown_field` naming the key; for comments, a non-empty `edits` is `comment_edit` (an `edits` that isn't an array is `input`); the list must be an array of objects (else `input`), where a missing `comments` is allowed as under `standard` and a missing `attachments` is `input`; each element's keys only `item`, `body`, `internal` (comments) or `item`, `filename`, `content`, `content_base64`, `content_type`, `comment` (attachments), else `unknown_field` naming the field; `item` must be a JSON string (a non-string is `input`, a missing one is `other_item`) that `item.Matches`, else `other_item` with params `tool` and `item.DisplayID()`. Check every element's keys before any `item`, so a batch reports `unknown_field` first, as `decideElements` does.
- `Message()`: `case RunRefusedOtherItem:` → `fmt.Sprintf("This run may only write to its own item, %s, so it may not use %s on another item.%s", d.Params["item"], d.Params["tool"], handOff)`.
- `api/internal/service/assistant.go:2158`: `assistant.DecideUnattended(r.rule, assistant.RunItem{}, ev.Tool, ev.Input)` for now; Task 2 passes the run's item.

- [ ] **Step 4: Run them and see them pass**

Run the Step 2 command, then `loom job run -d "ADEVT-877 service compiles" --mem 3 -- nix develop -c sh -c 'cd api && go vet ./internal/service/'`.
Expected: PASS, and vet clean.

- [ ] **Step 5: Docs**

`docs/claude/assistant-unattended-runs.md`: the **Cause** paragraph names `own_item` beside the other rules (comments without edits and attachments on the run's own item, `show_screen`, nothing else, reason `other_item`); add a trap: a new field of `add_comments`' comments or `add_attachments`' attachments in `mcp/` is refused under `own_item` as `unknown_field` until it joins the element list in `decideOwnItem`, and no test notices. `docs/ARCHITECTURE.md`'s "Unattended runs" bullet: add `own_item` to the rules it lists, in the same style.

- [ ] **Step 6: Commit**

```bash
git add api/internal/assistant/agents.go api/internal/assistant/agents_test.go api/internal/assistant/unattended.go api/internal/assistant/unattended_test.go api/internal/assistant/run_item.go api/internal/assistant/run_item_test.go api/internal/service/assistant.go docs/claude/assistant-unattended-runs.md docs/ARCHITECTURE.md
git commit -m "[ADEVT-877] The own_item unattended rule: comments and files on the run's own item"
```

---

### Task 2: A run carries its item

**Files:**
- Modify: `api/internal/service/assistant_run_turn.go` (`assistantRunMark`, `StartRun`, `ReattachRun`)
- Modify: `api/internal/service/assistant.go` (the `DecideUnattended` call in `handle`)
- Modify: `api/internal/service/assistant_run.go` (`AssistantRunChats.ReattachRun`, `Recover`)
- Test: `api/internal/service/assistant_run_turn_test.go`, `api/internal/service/assistant_run_test.go` (`runChatsMock.ReattachRun`)

**Interfaces:**
- Consumes: Task 1's `assistant.RunItem`, `assistant.UnattendedOwnItem`, `assistant.RunRefusedOtherItem`, the 4-argument `DecideUnattended`.
- Produces: `AssistantRunChats.ReattachRun(ctx context.Context, conv, runID uuid.UUID, rule string)` and `(*AssistantService).ReattachRun` with the same signature; `assistantRunMark.item assistant.RunItem`.

- [ ] **Step 1: Write the failing tests** (in `assistant_run_turn_test.go`; the run env's chat is on `acme/ADEVT-5`)

`TestRunApproval_OwnItemAllowsItsItemAndRefusesAnother`: `e.turn.Rule = assistant.UnattendedOwnItem`; `StartRun`; feed approval `ap-1` `add_comments` `{"comments":[{"item":"acme/ADEVT-5","body":"x"}]}` → the runner's first answer has `Allow == true`; feed `ap-2` `add_comments` `{"comments":[{"item":"ADEVT-6","body":"x"}]}` → the second answer is a refusal whose `Message` contains `ADEVT-5`; the refusal reported to the hooks has `Reason == assistant.RunRefusedOtherItem` and `Params["item"] == "ADEVT-5"`; the second stored approval's content has `auto == true` and `reason == "other_item"`.

`TestReattachRun_OwnItemJudgesByTheChatsItem`: as `TestReattachRun_MarksTheCurrentTurn`, but `e.svc.ReattachRun(ctx, e.conv, e.turn.RunID, assistant.UnattendedOwnItem)`; an `add_comments` on `ADEVT-5` is allowed and one on `ADEVT-6` refused with `other_item`.

`TestReattachRun_ItemLookupFailureRefusesEveryWrite`: delete the chat's item in the repo fake before `ReattachRun` (the fake's `GetItemRef` answers `ErrNotFound` for a deleted item); an `add_comments` on `ADEVT-5` is refused with `other_item`.

Every existing `e.svc.ReattachRun(e.conv, …)` call gains `ctx` (or `context.Background()`) first; `runChatsMock.ReattachRun` takes the context.

- [ ] **Step 2: Run them and see them fail**

Run: `loom job run -d "ADEVT-877 run tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/service/ -race -run "RunApproval|ReattachRun|Recover"'`
Expected: FAIL to compile (`ReattachRun` takes 3 arguments), then the own-item allows fail.

- [ ] **Step 3: Implement**

- `assistantRunMark` gains `item assistant.RunItem // the item a run's approvals are judged against`.
- `StartRun` sets `item: assistant.RunItem{Namespace: c.item.Namespace, ProjectKey: c.item.ProjectKey, Number: c.item.Number}` on the mark.
- `ReattachRun(ctx, conv, runID, rule)` reads `s.repo.GetItemRef(ctx, conv)` before taking `s.mu`; on error it logs a warning with `log.Ctx(ctx)` (run and conversation IDs) and keeps a zero `RunItem`, which `Matches` never matches. It sets the item on both the existing mark and a new one.
- `handle` passes `r.item` to `DecideUnattended`.
- `AssistantRunChats.ReattachRun` gains `ctx`; `Recover` passes its `ctx`.

- [ ] **Step 4: Run them and see them pass**

Run: `loom job run -d "ADEVT-877 service tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/service/ -race'`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/service/assistant_run_turn.go api/internal/service/assistant.go api/internal/service/assistant_run.go api/internal/service/assistant_run_turn_test.go api/internal/service/assistant_run_test.go
git commit -m "[ADEVT-877] A run carries its item, so own_item judges its writes after a restart too"
```

---

### Task 3: The built-in Designer and its migration

**Files:**
- Modify: `api/internal/assistant/agents.go` (`AgentKeyDesigner`, the `BuiltinAgents` entry)
- Create: `api/internal/assistant/designer_instructions.txt`
- Create: `api/internal/database/migrations/000107_create_designer_agent.up.sql`, `.down.sql`
- Test: `api/internal/assistant/agents_test.go`, `api/internal/database/designer_agent_migration_test.go` (new)
- Modify (tests the new row breaks): `api/internal/repository/assistant_agent_db_test.go:55`, `api/internal/repository/via_agent_db_test.go`
- Docs: `docs/claude/assistant-agents.md`, `docs/superpowers/specs/2026-12-13-assistant-agents-groundwork-design.md:536`

**Interfaces:**
- Consumes: Task 1's `UnattendedOwnItem`.
- Produces: `const AgentKeyDesigner = "designer"`; `BuiltinAgentByKey("designer")`.

- [ ] **Step 1: Write the failing tests**

`agents_test.go`, `TestBuiltinAgents_TheDesigner`: `BuiltinAgentByKey("designer")` equals `BuiltinAgent{Key: "designer", Name: "Designer", Description: "Turns a work item into an approved spec", Icon: "pen-tool", ToolSet: "author", UnattendedRule: "own_item", Instructions: strings.TrimSpace(<designer_instructions.txt>)}`.

`designer_agent_migration_test.go`, `TestDB_DesignerAgentMigration` (model: `assistant_agents_migration_test.go`; `make test-db` only):
1. `MigrateTo(106)`; seed a user, a project and item, a custom agent `key 'designer'` (tool set `reader`, rule `off`, instructions set) with an item chat of it, and a custom agent `key 'checker'` with rule `standard`.
2. `MigrateTo(107)`: the built-in row (`key = 'designer' AND builtin`) has the code entry's name, description, icon, tool set and rule, `model = 'opus'`, `effort = 'xhigh'`, NULL instructions; the old custom agent's key is `'designer-' || substr(id::text,1,8)` and its chat still points at its id.
3. Seed a Designer chat on the item, a comment with `via_agent_id` = the Designer, a run of the Designer (`assistant_runs`, as `run_agent_migration_test.go` seeds one), a `run_agent` transition action naming it, and set `checker`'s rule to `own_item`.
4. `MigrateTo(106)`: no `designer` built-in row; the comment's `via_agent_id` is NULL; the run's `agent_id` is the Assistant's; the action and the Designer's chat are gone; `checker`'s rule is `read_only`; the renamed custom agent keeps its new key.

`assistant_agent_db_test.go`: the list after migrations is `[Assistant, Designer, Reader]` (ordered `lower(name), id`); assert length 3 and the three IDs, reading the Designer's id by key.
`via_agent_db_test.go`: its custom agent `designer`/`Designer` becomes `drafter`/`Drafter` everywhere in the file (the built-in now holds the key).

- [ ] **Step 2: Run them and see them fail**

Run: `loom job run -d "ADEVT-877 agents tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/assistant/ -race -run BuiltinAgents'`
Expected: FAIL (`no built-in designer`).

- [ ] **Step 3: Implement**

- `designer_instructions.txt` (exact text; it names only `author` tools, which `TestPromptTools_BuiltinInstructionsNameTheirSetsTools` checks):

```text
You are the Designer. You turn the work item this chat is on into an approved design spec. You write no code and no implementation plan.

1. Read before you ask. Read the item with get_items, an earlier spec.md attached to it with read_attachments, and the code it touches with read_code, search_code, get_symbols, find_symbols and find_references. Never ask what the item or the code already answers.
2. Ask one question at a time, and only one whose answer changes what gets built. Where you can, propose an answer with your reason instead.
3. When a layout, a flow, or options that look different would be easier to see than read, show them with show_screen.
4. Before you write the spec, lay out two or three approaches with their trade-offs and your recommendation, and let the user pick one.
5. Write the spec in Markdown: why, goals, non-goals, constraints, the approaches and the one picked, the design, and what is left to the builder. Revise it with the user until they approve it.
6. Once they approve it, upload it to the item as spec.md with add_attachments, then leave one hand-off comment with add_comments that names the attachment and suggests moving the item from Design to Plan.

Never change the item's status, assignee or due date, and write only to this item.
```

- `agents.go`: `AgentKeyDesigner`, `//go:embed designer_instructions.txt`, the entry after the Assistant's.
- Migration: create the pair with `nix develop -c make migrate-new name=create_designer_agent` (it must be 000107; if the target can't run, create the two files by hand with that number). Up:

```sql
-- The built-in Designer (ADEVT-877). Its key, tool set and rule come from code
-- (api/internal/assistant/agents.go); its model and effort are the row's, which
-- an admin may change. A custom agent that already holds the key keeps its row,
-- chats and runs under a new key: everything points at an agent by id.
UPDATE assistant_agents
SET key = 'designer-' || substr(id::text, 1, 8), updated_at = now()
WHERE key = 'designer' AND NOT builtin AND deleted_at IS NULL;

INSERT INTO assistant_agents (key, name, description, icon, tool_set, unattended_rule, model, effort, builtin)
VALUES ('designer', 'Designer', 'Turns a work item into an approved spec', 'pen-tool', 'author', 'own_item', 'opus', 'xhigh', true);

COMMENT ON COLUMN assistant_agents.unattended_rule IS 'off, read_only, standard or own_item; a built-in agent''s comes from code';
```

  Down, in this order, each statement keyed on `(SELECT id FROM assistant_agents WHERE key = 'designer' AND builtin)`: comments' `via_agent_id` to NULL; delete its transition actions; re-point its runs' `agent_id` to the built-in Assistant's (they keep `agent_name`); delete its conversations (messages and screens cascade, runs' `conversation_id` goes NULL); delete its row; set any agent's `own_item` rule to `read_only` (the nearest rule an older build knows that still runs); restore the column comment to `'off, read_only or standard; a built-in agent''s comes from code'`. The renamed custom agent keeps its new key.
- Fix the two repository tests as Step 1 says.

- [ ] **Step 4: Run them and see them pass**

Run: `loom job run -d "ADEVT-877 assistant+service" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/assistant/ ./internal/service/ -race'`, then `loom job run -d "ADEVT-877 test-db" --mem 4 -- nix develop -c make test-db`.
Expected: PASS, including `TestPromptTools_BuiltinInstructionsNameTheirSetsTools`, `TestDB_DesignerAgentMigration`, `TestDB_AssistantAgentRepository…` and the via-agent DB test.

- [ ] **Step 5: Docs**

`docs/claude/assistant-agents.md`: in "Adding a built-in agent", name the Designer (`designer`, migration `000107_create_designer_agent`) beside the Assistant as the models; add to step 2 that a built-in's migration renames a live custom agent holding its key first, and may set the row's model and effort. Groundwork spec line 536: "The Designer's own rule … is ADEVT-877's" becomes a pointer to `own_item` and `docs/superpowers/specs/2026-12-15-designer-agent-design.md`.

- [ ] **Step 6: Commit**

```bash
git add api/internal/assistant/agents.go api/internal/assistant/agents_test.go api/internal/assistant/designer_instructions.txt api/internal/database/migrations/000107_create_designer_agent.up.sql api/internal/database/migrations/000107_create_designer_agent.down.sql api/internal/database/designer_agent_migration_test.go api/internal/repository/assistant_agent_db_test.go api/internal/repository/via_agent_db_test.go docs/claude/assistant-agents.md docs/superpowers/specs/2026-12-13-assistant-agents-groundwork-design.md
git commit -m "[ADEVT-877] The built-in Designer: author tools, own_item, opus at xhigh"
```

---

### Task 4: The web knows the Designer, the rule and the reason

**Files:**
- Modify: `web/src/utils/assistantAgents.ts:24` (`RESERVED_AGENT_KEYS`), `:31` (`UNATTENDED_RULES`)
- Modify: `web/src/components/assistant/ApprovalCard.tsx:13` (`AUTO_REASONS`)
- Modify: every locale in `web/src/i18n/` (`en`, `ar`, `de`, `es`, `fr`, `ja`, `ko`, `pt`, `zh`)
- Test: `web/src/utils/assistantAgents.test.ts`

**Interfaces:**
- Consumes: the rule name `own_item` and the reason `other_item` with params `tool`, `item` (Task 1).

- [ ] **Step 1: Write the failing tests**

In `assistantAgents.test.ts`: the refused-keys list at line 71 gains `'designer'`; a test that `ruleLabelKeys('own_item')` is `{ label: 'assistantAgents.rule.own_item.label', description: 'assistantAgents.rule.own_item.description' }`.

- [ ] **Step 2: Run them and see them fail**

Run: `loom job run -d "ADEVT-877 vitest" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/assistantAgents.test.ts'`
Expected: FAIL on `designer` and `own_item`.

- [ ] **Step 3: Implement**

- `RESERVED_AGENT_KEYS` gains `'designer'`; `UNATTENDED_RULES` gains `'own_item'` last; `AUTO_REASONS` gains `'other_item'`.
- `en.json` (beside their neighbours):
  - `"assistant.autoApproval.reasons.other_item": "this run may only write to its own item, {{item}}, so it may not use {{tool}} on another"`
  - `"assistantAgents.rule.own_item.label": "Writes only to its item"`
  - `"assistantAgents.rule.own_item.description": "A move can run it. Its read tools run as always; it may add comments and files to the item it runs on, and nothing else."`
- The same three keys translated in every other locale, keeping `{{item}}` and `{{tool}}`.

- [ ] **Step 4: Run them and see them pass**

Run: `loom job run -d "ADEVT-877 test-web" --mem 4 -- nix develop -c make test-web`
Expected: PASS (eslint, Vitest including the `i18n completeness` suite, `tsc -b && vite build`).

- [ ] **Step 5: Commit**

```bash
git add web/src/utils/assistantAgents.ts web/src/utils/assistantAgents.test.ts web/src/components/assistant/ApprovalCard.tsx web/src/i18n/*.json
git commit -m "[ADEVT-877] Web: the Designer's key is reserved, and own_item and other_item have words"
```

---

### Task 5: End-to-end

**Files:**
- Modify: `test/e2e/stubs/assistant/server.mjs` (a `stub-run-other-item` script, and its line in the header comment)
- Modify: `test/e2e/tests/admin/assistant-agent-runs.spec.ts` (an `own_item` test)
- Modify: `test/e2e/tests/admin/assistant-agents.spec.ts` (the Designer in the list)
- Modify: `test/e2e/tests/admin/assistant-agents-dock.spec.ts` (`:210`, `:235`, the test at `:487`)
- Modify: `test/e2e/tests/admin/assistant.spec.ts:1351`

**Interfaces:**
- Consumes: Tasks 1–4 as deployed by the stack.

- [ ] **Step 1: The stub**

A turn with no skill whose text (after the page context) starts with `stub-run-other-item <REF>` plays, with the page's item as its own: approval of `add_comments` `{ comments: [{ item: <REF>, body: RUN_COMMENT }] }` (applied only if allowed), then `add_comments` `{ comments: [{ item, body: RUN_COMMENT }] }` on its own item (applied if allowed), and replies `Run done.`. Reuse `runTurn`'s loop by giving it the step list; check the trigger before the `stub-run-prompt` branch. Document it in the header comment beside `stub-run-prompt`.

- [ ] **Step 2: The specs**

- `assistant-agent-runs.spec.ts`, after the `standard` test: `"under own_item a run writes to its item and is refused another"`: create a second item `other` in the project; update the agent's rule to `own_item`; update the action's prompt to `stub-run-other-item ${proj().key}-${other.item_number}` (`api.updateTransitionAction`), and restore the prompt in a `finally`; move a backlog item to open; in its agent chat expect 2 `assistant-approval-resolved`, one with text `Refused: this run may only write to its own item, ${displayId}, so it may not use add_comments on another`; poll until the moved item's comments contain `Stub run hand-off.`; `other` has no such comment.
- `assistant-agents.spec.ts`: `"the Designer is listed as a built-in"`: on the agents page, the row named `Designer` shows the built-in badge, `Turns a work item into an approved spec`, `author · Writes only to its item` and `opus · xhigh`.
- `assistant-agents-dock.spec.ts`: the Designer is always on offer now. At `:210` and `:235` replace `expect(tabs.plus).toHaveCount(0)` with opening the `+` menu and expecting no `/^Reader/` menu item and a `/^Designer/` one (close the menu with Escape after); at `:235` the focus check stays, and the comment no longer says the Reader is the only agent. Rename the test at `:487` to `"an admin's dock offers the Designer beside the Assistant"`: the group has the Assistant tab, the loom Agent tab and `+` (3 buttons), and the `+` menu lists `/^Designer/`.
- `assistant.spec.ts:1351`: replace `toHaveCount(0)` on `dock-tabs` with: the tab row shows the Assistant tab and no `Agent` tab (loom is off).

- [ ] **Step 3: Run the agent projects in a private stack**

Follow `docs/claude/e2e-one-spec-docker.md` with `C="docker compose -f docker-compose.e2e.yml -p weaver-e2e-adevt877"`, through one `loom job run --mem 4` script (`#!/usr/bin/env bash`), running projects `setup`, then `admin-assistant-agents-dock`, `admin-assistant-agent-runs`, `admin-assistant-agents`, `admin-assistant-screens` with `--no-deps --workers=2`, and `tests/admin/assistant.spec.ts` in `admin` with `--no-deps --workers=2`.
Expected: all pass. Then `down -v --rmi local --remove-orphans`.

- [ ] **Step 4: Commit**

```bash
git add test/e2e/stubs/assistant/server.mjs test/e2e/tests/admin/assistant-agent-runs.spec.ts test/e2e/tests/admin/assistant-agents.spec.ts test/e2e/tests/admin/assistant-agents-dock.spec.ts test/e2e/tests/admin/assistant.spec.ts
git commit -m "[ADEVT-877] E2E: an own_item run is refused another item, the Designer is listed and always on offer"
```

---

### Task 6: Final gates and the done-when

- [ ] **Step 1:** `loom job run -d "ADEVT-877 make test" --mem 4 -- nix develop -c env GOFLAGS=-p=2 make test` → PASS (`test-api`, `test-mcp`, `test-web`, `lint-docs`, `lint-ci`).
- [ ] **Step 2:** `loom job run -d "ADEVT-877 full E2E" --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e` → PASS.
- [ ] **Step 3:** The spec's status becomes `implemented`; commit it (`[ADEVT-877] Spec: implemented`).
- [ ] **Step 4 (manual, with Aidan):** with a real runner, a Designer chat on an item reads its repository's code, shows a screen and uploads `spec.md`. The stub never starts `claude`, so no gate covers this.
