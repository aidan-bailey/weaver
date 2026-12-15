# Screens in an Assistant Chat Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** An assistant agent on the `author` tool set calls `show_screen(title, html)`; Weaver keeps the screen on the chat, draws it in a panel beside the dock's chat over the page, and a click on a `data-choice` element reaches the agent with the user's next message as a data block.

**Architecture:** A Weaver MCP tool posts the screen to `POST /api/v1/assistant/screens` with the chat's own key; the API finds the chat from the key and stores the screen in `assistant_screens`. The web lists a chat's screens, composes each with Weaver's copy of the companion frame and helper, and draws it through `mockupFrameProps`. The helper posts clicks to the page; the page holds them as chips and sends them with the next message, which the API turns into a `[Weaver screen picks …]` block.

**Tech Stack:** Go (chi, database/sql, Postgres) in `api/`; Go MCP server (`mark3labs/mcp-go`) in `mcp/`; React, TanStack Query, i18next, Vitest in `web/`; Playwright E2E with the assistant stub in `test/e2e/`.

**Spec:** `docs/superpowers/specs/2026-12-15-assistant-screens-design.md` (approved). Read it before each task: this plan fixes names, files and tests; the spec says what the behaviour is and why.

## Global Constraints

- Edit only under `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-875-brainstorm-companio_18f1557160aeb1f4`, never the main checkout.
- Commit messages start with `[ADEVT-875]`. Never add a `Co-Authored-By` trailer (this worktree has no commit hook to reject it). Stage and commit by path (`git add <paths>`), never `git add -A`, `.` or `commit -a`.
- Run Go, make and npm through `nix develop -c …` (mise is not installed on this machine).
- Run every build, test, lint and typecheck through loom's queue, in the foreground: `loom job run -d "<what>" --mem <GB> -- <cmd>` (Go package tests `--mem 3`; `make test` with `GOFLAGS=-p=2` and `--mem 4`; E2E with `--lock weaver-e2e --mem 4` and Playwright `--workers=2`). Never background a job and wait on it.
- You may update an assertion in another test when this plan's change legitimately moves it (a pinned list, a count); say so in your report.
- Caps, verbatim from the spec: a screen's `html` at most 256 KiB as UTF-8 (`262144` bytes); a `title` 1 to 80 characters after trimming, control characters removed; at most 100 screens a chat; at most 20 picks in a send and 20 held in the page; in the page a pick's `choice` and `id` cut to 100 characters and `text` to 200.
- New rows use UUIDv7 IDs and UTC times.
- Every keyed error goes in `web/src/i18n/en.json` and the 8 other locales (`ar de es fr ja ko pt zh`) as `errors.<key>`, translated.
- Draw a screen only through `mockupFrameProps` (`web/src/utils/agentMockup.ts`). `MOCKUP_CSP` and its pinned test stay unchanged.
- The Assistant (`assistant` set) must not change: its tools, its composed prompt (`TestRenderAssistantPrompt_ItemGolden` and its neighbours pass unchanged), its dock. No request for screens is made for an agent whose set lacks `show_screen`.
- Screen query keys are rooted at `'assistant'` (`['assistant', 'screens', …]`), because `useAssistantConversation`'s broad invalidation (`web/src/hooks/useAssistant.ts`, `queryKey[0] !== 'assistant'`) refetches every other root after each write tool and turn. (The spec says "outside the assistant's own keys"; this root meets the spec's reason, which is not being refetched by broad invalidations, and the spec's wording would not.)
- Read the dock through the narrowest hook of `web/src/hooks/useDock.ts`. Vitest tests pure modules only; UI behaviour is proved in E2E.

## Review Focus

1. **A fragment holding `$&`, `$1` or `$$`** (common in pasted code or prices): the frame must contain it verbatim. A `String.replace` with a string replacement expands them. Test in Task 6.
2. **A full document whose `</body>` is upper case, appears inside a script string, or is missing**: the helper must be injected exactly once, before the last case-insensitive `</body>`, else appended. Test in Task 6.
3. **A click that arrives after the user switched chat or item**: the pick must be held on the chat whose screen it was made on, never on the chat now shown, and a message from a frame that is no longer shown is dropped. Test in Task 7 (`holdPickFor` keyed by the frame's chat) and Task 8's listener.
4. **Pick values carrying U+2028/U+2029, a bidi override or `[End screen picks]`**: they must stay inside their own quoted line (`cleanText` keeps Zl/Zp/Cf, but `%q` escapes them). Test in Task 4.
5. **A screen at the cap that is all `<`, `>` and `&`**: Go's JSON encoder writes each as six bytes, so the request is about 1.5 MiB. It must be accepted through the route's 2 MiB cap, and one byte over 256 KiB of HTML must be refused with `assistant_screen_too_large`. Test in Task 2.

---

### Task 1: The screens table and its store

**Files:**
- Create: `api/internal/database/migrations/000105_create_assistant_screens.up.sql`, `…down.sql` (`nix develop -c make migrate-new name=create_assistant_screens`, then fill them)
- Create: `api/internal/model/assistant_screen.go`
- Create: `api/internal/repository/assistant_screen.go`
- Modify: `api/internal/repository/assistant.go` (`ResetConversation`)
- Test: `api/internal/repository/assistant_screen_test.go`, `api/internal/repository/assistant_screen_db_test.go`

**Interfaces:**
- Produces (model):
  ```go
  // AssistantScreen is one screen an agent showed on its chat with show_screen.
  type AssistantScreen struct {
      ID             uuid.UUID `json:"id"`
      ConversationID uuid.UUID `json:"-"`
      Number         int       `json:"number"`
      Title          string    `json:"title"`
      HTML           string    `json:"html,omitempty"` // empty in lists
      Bytes          int       `json:"bytes"`
      CreatedAt      time.Time `json:"created_at"`
  }
  const (
      AssistantScreenMaxBytes      = 256 << 10
      AssistantScreenTitleMaxRunes = 80
      AssistantScreensPerChat      = 100
      AssistantPicksMax            = 20
  )
  ```
- Produces (methods on `*repository.AssistantRepository`):
  - `ConversationByAPIKey(ctx context.Context, keyID uuid.UUID) (*model.AssistantConversation, error)`: the chat whose `api_key_id` is `keyID`; `model.ErrNotFound` when none.
  - `CreateScreen(ctx context.Context, conv uuid.UUID, title, html string, max int) (*model.AssistantScreen, error)`: one transaction that locks the chat's row, counts and numbers its screens, and inserts. It returns an error wrapping `model.ErrConflict` when the chat already holds `max`, and `model.ErrNotFound` when the chat doesn't exist.
  - `ListScreens(ctx context.Context, conv uuid.UUID) ([]model.AssistantScreen, error)`: oldest first (`ORDER BY number`), `HTML` empty, `Bytes` from `octet_length(html)`.
  - `GetScreen(ctx context.Context, conv, id uuid.UUID) (*model.AssistantScreen, error)`: with `HTML`; `model.ErrNotFound` when that chat has no such screen.
  - `ScreensByID(ctx context.Context, conv uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]model.AssistantScreen, error)`: without HTML; an ID the chat lacks is absent from the map.

- [ ] **Step 1: Write the migration.** The up file creates `assistant_screens` exactly as the spec's section 2 shows (with `ON DELETE CASCADE` and `UNIQUE (conversation_id, number)`), with a comment naming ADEVT-875. The down file drops it.
- [ ] **Step 2: Write the failing DB test** `TestDB_AssistantScreens` in `assistant_screen_db_test.go` (header comment as in `run_agent_db_test.go`: it needs Postgres and runs under `make test-db`). Seed a user and two conversations directly, then assert:
  - three `CreateScreen` calls give numbers 1, 2, 3; `ListScreens` returns them in that order with `HTML == ""` and `Bytes == len(html)`;
  - `GetScreen(convB, idOfConvA)` is `model.ErrNotFound`;
  - with `max = 3`, a fourth `CreateScreen` returns an error that `errors.Is(err, model.ErrConflict)`;
  - ten goroutines calling `CreateScreen` on a fresh chat at once get numbers 1 to 10, each once;
  - `ScreensByID(convA, [a1, b1, random])` holds only `a1`;
  - `ResetConversation(convA)` leaves `ListScreens(convA)` empty, and the next `CreateScreen` is number 1;
  - deleting the conversation row deletes its screens;
  - `ConversationByAPIKey` finds the chat after `SetAPIKey`, and is `model.ErrNotFound` for a random key.
- [ ] **Step 3: Write `assistant_screen_test.go`** pinning the queries' text as the repository's other `_test.go` files do. The lock statement selects only the chat's own `id` (`api/CLAUDE.md`'s `FOR UPDATE` rule), and the count and max read comes after it in a second statement.
- [ ] **Step 4: Implement** the model file and the five methods, and add `DELETE FROM assistant_screens WHERE conversation_id = $1` to `ResetConversation`'s transaction, before the conversation update.
- [ ] **Step 5: Check every new query** with `scripts/pg-scratch.sh` and `PREPARE` (`docs/claude/checking-sql-against-postgres.md`).
- [ ] **Step 6: Run** `loom job run -d "ADEVT-875 repo tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/repository/... -race'` and `loom job run -d "ADEVT-875 db tests" --mem 3 -- nix develop -c make test-db`. Expected: PASS, `TestDB_AssistantScreens` among them.
- [ ] **Step 7: Commit** `[ADEVT-875] Screens: the assistant_screens table and its store`.

### Task 2: The screen routes and the agents list's `screens` flag

**Files:**
- Create: `api/internal/service/assistant_screen.go`, `api/internal/service/assistant_screen_test.go`
- Modify: `api/internal/service/assistant.go` (`AssistantDeps.Screens`, the service field, `ListAgents`' summary)
- Modify: `api/internal/assistant/toolsets.go` (the constant only)
- Create: `api/internal/handler/assistant_screen.go`, `api/internal/handler/assistant_screen_test.go`
- Modify: `api/internal/handler/assistant.go` (`Routes`: the two reads; the agents response), `api/cmd/server/main.go` (the POST route with its cap; `Screens: assistantRepo`)
- Modify: `web/src/i18n/*.json` (5 error keys)

**Interfaces:**
- Consumes: Task 1's model and repository methods.
- Produces:
  - `assistant.ToolShowScreen = "show_screen"` in `toolsets.go`.
  - In `service`: `type AssistantScreenStore interface { ConversationByAPIKey; CreateScreen; ListScreens; GetScreen; ScreensByID }`, with Task 1's signatures, and `AssistantDeps.Screens AssistantScreenStore`. When nil, every screen method returns `model.ErrUnavailable`.
  - `func (s *AssistantService) ShowScreen(ctx context.Context, info *model.AuthInfo, title, html string) (*model.AssistantScreen, error)`
  - `func (s *AssistantService) ListScreens(ctx context.Context, info *model.AuthInfo, conv uuid.UUID) ([]model.AssistantScreen, error)`
  - `func (s *AssistantService) Screen(ctx context.Context, info *model.AuthInfo, conv, screen uuid.UUID) (*model.AssistantScreen, error)`
  - `AssistantAgentSummary` gains `Screens bool \`json:"screens"\``: the agent's set has `show_screen`. `GET /assistant/agents` carries it.
  - `handler.AssistantScreenMaxBody = 2 << 20`.
  - Error keys: `assistant_screens_no_chat` (403), `assistant_screens_not_allowed` (403), `assistant_screen_title_invalid` (400, param `max`), `assistant_screen_too_large` (400, param `max`), `assistant_screen_limit` (409, param `max`).

- [ ] **Step 1: Write the failing handler tests** in `assistant_screen_test.go`. Use `httptest` with a chi router that mounts `Routes` and registers `POST /screens` with `middleware.MaxBodySize(AssistantScreenMaxBody)`, as `main.go` will. Use the in-package fakes of the existing assistant handler tests. Cases:
  - `TestShowScreen_ChatKeyStoresTheNextNumber`: an auth info whose `KeyID` a chat of an agent with `show_screen` holds gets 201 with `number`, `title` and no `html`.
  - `TestShowScreen_KeyNoChatHolds`: a JWT (`KeyID` nil), a personal user key that no chat holds, and a system key each get 403 with `error_key` `assistant_screens_no_chat`.
  - `TestShowScreen_AgentWithoutTheTool`: the key of an Assistant chat gets 403 `assistant_screens_not_allowed`.
  - `TestShowScreen_TitleChecks`: a title of spaces only, a title of control characters only, and an 81-rune title each get 400 `assistant_screen_title_invalid`. An 80-rune title holding multibyte runes is accepted, and a title with a newline inside is stored without it.
  - `TestShowScreen_SizeChecks`: empty `html` and `262145` bytes get 400 `assistant_screen_too_large`. Exactly `262144` bytes of `<` is accepted through the route's cap (Review Focus 5).
  - `TestShowScreen_UnknownBodyKey`: `{"title":"x","html":"y","chat":"…"}` gets 400.
  - `TestShowScreen_101stScreen`: gets 409 `assistant_screen_limit`.
  - `TestListScreens_OtherUsersChat` and `TestScreen_OtherUsersChat`: both get 404. `TestListScreens_NoHTML`: the list rows carry no `html` key.
  - `TestAgents_ScreensFlag`: `GET /agents` gives `screens: true` for an agent whose set has `show_screen` and `false` for the Assistant.
- [ ] **Step 2: Write the service tests** in `assistant_screen_test.go`, following the service's existing fakes. Cover the order of checks:
  1. gate;
  2. `KeyID == uuid.Nil` or `KeyType != model.KeyTypeUser` → no_chat (a chat's key is a user key, `mintKey`);
  3. `ConversationByAPIKey` not found → no_chat;
  4. `agentByID` then `Set.Has(assistant.ToolShowScreen)` → not_allowed;
  5. the title (`cleanText`-style removal of control characters, trim, then 1..80 runes) → title_invalid;
  6. html → too_large;
  7. `CreateScreen` with `model.AssistantScreensPerChat`, where a `model.ErrConflict` becomes the keyed limit error.
  
  Also test that `ListScreens` and `Screen` go through `resolve(ctx, info, conv, false)`.
- [ ] **Step 3: Implement** the service file, the constant, the deps field and the summary flag. In the handler, a keyed `model.ErrForbidden` is written with `writeErrorFromService(w, 403, CodeForbidden, err)`: `handleAssistantError` drops the key for 403, so leave it unchanged for the other routes and call the keyed path from the screen handlers only. `ShowScreen` decodes `{title, html}` with `DisallowUnknownFields` under `http.MaxBytesReader(w, r.Body, AssistantScreenMaxBody)`.
- [ ] **Step 4: Wire** `main.go`. Inside the `/assistant` route, before `assistantHandler.Routes(r)`, add `r.With(middleware.MaxBodySize(handler.AssistantScreenMaxBody)).Post("/screens", assistantHandler.ShowScreen)`, and set `Screens: assistantRepo` in `assistantDeps`. Add the reads to `Routes` after the `/conversations/{conversationId}` routes: `GET /conversations/{conversationId}/screens` and `GET /conversations/{conversationId}/screens/{screenId}`.
- [ ] **Step 5: Add the five `errors.*` keys** to all nine locale files.
- [ ] **Step 6: Run** the handler and service packages (`loom job run -d "ADEVT-875 screen routes" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/handler/... ./internal/service/... -race'`) and the i18n suite (`loom job run -d "ADEVT-875 i18n" --mem 2 -- nix develop -c sh -c 'cd web && npx vitest run src/i18n'`). Expected: PASS.
- [ ] **Step 7: Commit** `[ADEVT-875] Screens: POST /assistant/screens from a chat's key, the reads, and the agents' screens flag`.

### Task 3: `show_screen` in every place a tool name lives

**Files:**
- Modify: `mcp/toolset.json`, `mcp/toolset.go`, `mcp/main.go`, `mcp/client.go`
- Create: `mcp/tool_show_screen.go`, `mcp/tool_show_screen_test.go`
- Modify: `api/internal/assistant/toolsets.go`, `api/internal/assistant/toolsets_test.go`, `api/internal/assistant/unattended.go`, `api/internal/assistant/runner/summary.go`, `api/internal/assistant/runner/summary_test.go`
- Modify: `web/src/utils/assistantRefresh.ts`, `web/src/utils/assistantRefresh.test.ts`, `web/src/utils/assistantToolset.test.ts`
- Modify: `test/e2e/stubs/assistant/server.mjs`, `test/e2e/lib/assistant.ts`

**Interfaces:**
- Consumes: Task 2's `POST /api/v1/assistant/screens` (body `{title, html}`; 201 `{id, number, title, created_at, bytes}`).
- Produces:
  - `mcp/toolset.json` entry `{"name": "show_screen", "kind": "write", "sets": ["author"], "no_ask": true}`. `toolSpec` gains `NoAsk bool \`json:"no_ask,omitempty"\``: a write tool the runner sets run without asking. Only a `write` tool may carry it; `TestToolSpecs_Consistent` (`mcp/foundation_test.go`) checks that.
  - The `author` entry of `ToolSets` gains `{"show_screen", ToolWrite}` and `ExtraNoAsk: []string{"show_screen"}`, with a comment: it stores a screen on the chat and changes no Weaver data.
  - `func (c *Client) ShowScreen(title, html string) (*Screen, error)` in `mcp/client.go`, where `Screen` is `{ID string; Number int; Title string}` copied from Task 2's response.
  - Web: `export const NO_ASK_WRITE_TOOLS: readonly string[] = ['show_screen']` in `web/src/utils/assistantRefresh.ts`.
  - Stub: a message containing `show screen` plays the screen script. `POST /__stub/next-screen {title, html}` (no auth) sets the next screen once, and the E2E helper is `setStubScreen(request, {title, html})` in `test/e2e/lib/assistant.ts`.

- [ ] **Step 1: Write the failing MCP tests** in `tool_show_screen_test.go` with `newFakeAPI` and `runTool`, without `t.Parallel()`. Copy the fake reply from Task 2's handler response and name the struct in a comment.
  - `TestShowScreen_PostsAndNamesTheNumber`: one `POST /api/v1/assistant/screens` with the exact body. The result text is `Showed screen 3 ("Layouts") beside the chat. The user's clicks on it reach you with their next message.`
  - `TestShowScreen_RefusesBeforeAnyRequest`: a missing title, a blank title, an 81-rune title, empty html, `262145` bytes of html, and an unknown key `chat`. Each is a tool error with no request.
  - `TestShowScreen_PassesTheAPIError`: a 403 `assistant_screens_no_chat` from the fake comes back as the tool's error, with the key in it.
  
  `show_screen` takes one screen, not a list: a screen is one page, and nothing needs several in one call. So `checkTargets` and `report` don't apply. Say so in the file's comment.
- [ ] **Step 2: Implement** the tool (`rawTool`; schema `required: ["title","html"]`, `additionalProperties` false). Its description says:
  - a fragment is wrapped in the companion's frame: classes `options`/`option`, `cards`/`card`, `mockup`, `split`, `pros-cons`, `mock-*`; `toggleSelect(this)`; `data-choice` records a click;
  - a document starting `<!doctype` or `<html` is drawn as is;
  - what the page may load: scripts and styles inline or https; images and fonts `data:` or https; no fetch, socket or form post;
  - a click reaches you with the user's next message;
  - the 256 KiB cap.
  
  Register it in `toolImpls`, add the client method and the JSON entry.
- [ ] **Step 3: Run** `loom job run -d "ADEVT-875 mcp" --mem 3 -- nix develop -c sh -c 'cd mcp && go test ./... -race'`. Expected: PASS, including `TestToolDefinitions_FitTheSizeTarget` for every set (shorten the new description first if `author` goes over).
- [ ] **Step 4: Write the failing API tests**:
  - in `toolsets_test.go`, extend `TestToolSets_NoAskIsReadPlusExtras` (or add `TestToolSets_ExtraNoAskIsTheJSONsNoAskTools`): each set's `ExtraNoAsk` equals the `no_ask` tools of `mcp/toolset.json` in that set;
  - update `TestToolSet_AuthorAsksForItsWrites` so `NoAsk()` ends with `read_attachments, show_screen`;
  - in `summary_test.go`, add `TestSummarize_ShowScreenIsItsTitle`: `Summarize("show_screen", {"title":"Layouts","html":"<h2>…"})` is `Layouts`, and a 70-rune title is cut at `summaryValueRunes`.
- [ ] **Step 5: Implement** the `author` entry, the `unattendedTools` row `"show_screen": unattendedAllowed` (comment: no-ask, so a run never asks; stores a screen, changes no Weaver data), and the summary case.
- [ ] **Step 6: Write the failing web tests**:
  - in `assistantToolset.test.ts`, the approval-card test excludes the `no_ask` tools, and a new case checks that every `no_ask` tool of `mcp/toolset.json` is in `NO_ASK_WRITE_TOOLS` and vice versa;
  - in `assistantRefresh.test.ts`, `assistantEventChangesData({type:'tool_finished', tool:'mcp__weaver__show_screen'})` is `false`.
  
  Then implement.
- [ ] **Step 7: The stub.** Add the `show screen` script and `/__stub/next-screen` to the header comment and the code. The script:
  1. Posts the screen with `weaverCall(proc, 'POST', '/assistant/screens', {title, html})`. The default is title `Pick a layout` and a fragment with two `.option` elements, `data-choice="a"` (`A · Inside`) and `"b"` (`B · Over`), each with `onclick="toggleSelect(this)"`.
  2. Emits `tool_started` and then `tool_finished` with `tool: 'show_screen'` and `summary: title`.
  3. Replies `Showed it.`
  
  An API error emits `tool_finished` with `is_error: true` and replies `Screen failed.`. Add `setStubScreen` to `lib/assistant.ts`.
- [ ] **Step 8: Run** the assistant package and runner tests (`go test ./internal/assistant/...`), and the web suite for the two files plus `npm run lint`. Expected: PASS.
- [ ] **Step 9: Commit** `[ADEVT-875] show_screen: the MCP tool, the author set's no-ask extra, its summary and the stub's script`.

### Task 4: Picks on the server

**Files:**
- Modify: `api/internal/model/assistant_screen.go` (pick types)
- Create: `api/internal/service/assistant_picks.go`, `api/internal/service/assistant_picks_test.go`
- Modify: `api/internal/service/assistant.go` (`SendMessage`, `send`, the stored message, the text check)
- Modify: `api/internal/handler/assistant.go` (`assistantSendRequest.Picks`; `SendByID`), `api/internal/handler/assistant_test.go`
- Modify: `test/e2e/stubs/assistant/server.mjs` (`PICKS_END`)
- Modify: `web/src/i18n/*.json` (2 error keys)

**Interfaces:**
- Consumes: Task 2's `AssistantScreenStore.ScreensByID`.
- Produces:
  ```go
  // AssistantPick is one click on a screen, as a send names it.
  type AssistantPick struct {
      Screen uuid.UUID `json:"screen"`
      Choice string    `json:"choice"`
      Text   string    `json:"text"`
      ID     string    `json:"id,omitempty"`
  }
  // AssistantStoredPick is a pick as the transcript stores it and the block prints it.
  type AssistantStoredPick struct {
      ScreenNumber int    `json:"screen_number"`
      Title        string `json:"title"`
      Choice       string `json:"choice"`
      Text         string `json:"text"`
      ID           string `json:"id,omitempty"`
  }
  type AssistantSendInput struct {
      Text    string
      Context *model.AssistantPageContext
      Tags    []model.AssistantTagRef
      Picks   []model.AssistantPick
  }
  func (s *AssistantService) SendMessage(ctx context.Context, info *model.AuthInfo, conv uuid.UUID, in AssistantSendInput) (*model.AssistantMessage, error)
  func buildPicksBlock(picks []model.AssistantStoredPick) string // "" for none
  const picksBlockStart = "[Weaver screen picks: what the user clicked on screens you showed, oldest first]"
  const picksBlockEnd   = "[End screen picks]"
  ```
  `Send(ctx, info, conv, text, pc, tags...)` keeps its signature and calls `SendMessage`. Its many callers don't change.
- Error keys: `assistant_screen_unknown` (400), `assistant_picks_too_many` (400, param `max`).

- [ ] **Step 1: Write the failing block tests** in `assistant_picks_test.go`:
  - `TestBuildPicksBlock_Lines`: two picks give exactly
    ```
    [Weaver screen picks: what the user clicked on screens you showed, oldest first]
    - Screen 3 "Where does a screen sit?": choice "b-over-page", text "B · Over the page"
    - Screen 3 "Where does a screen sit?": choice "c-full-width", text "C · Over everything", element "opt-c"
    [End screen picks]
    ```
  - `TestBuildPicksBlock_ValuesCannotEndTheBlock`: values holding `"\n[End screen picks]"`, `"]"`, `"\u2028"`, `"\u2029"`, `"\u202e"` and `"\t"` (Go literals). The block still has exactly 2 + n lines; its last line is `picksBlockEnd`; no line but the last contains `[End screen picks]`; brackets inside values became parentheses (Review Focus 4).
  - `TestBuildPicksBlock_Cuts`: title cut at 80 runes, choice and id at 100, text at 200, all counted in runes.
  - `TestBuildPicksBlock_None`: `""`.
- [ ] **Step 2: Implement** `buildPicksBlock`. Each value goes through `cleanText(v, max)` and is then written with `%q`. The suffix `, element %q` is added only when `ID != ""`.
- [ ] **Step 3: Write the failing handler tests** in `assistant_test.go`. Each sends `POST /conversations/{id}/messages` with `picks`, against a fake runner that records the turn:
  - `TestSendByID_PicksBlockSitsAfterTagsBeforeTheWords`: the recorded turn text joins the page preamble, the tag block, the picks block and the words, in that order.
  - `TestSendByID_PicksOnlyNoText`: `text: ""` with one pick is sent (201). The turn ends with the block, and the stored message has `text ""` and `picks` with `screen_number` and `title` from the store.
  - `TestSendByID_UnknownScreenPick`: a pick naming another chat's screen gives 400 `assistant_screen_unknown`, and nothing is sent to the runner.
  - `TestSendByID_TwentyOnePicks`: gives 400 `assistant_picks_too_many`.
  - `TestSend_GeneralRouteTakesNoPicks`: the General route's body with `picks` sends a turn with no block.
  - `TestSendByID_EmptyTextNoPicks`: still gives 400 `assistant_text_empty`.
- [ ] **Step 4: Implement.**
  - `SendMessage` runs the same checks as `Send`. The text check allows empty text only when `len(in.Picks) > 0`, and the 16 KiB cap is unchanged.
  - It resolves picks with `ScreensByID` after `resolve`. More than `AssistantPicksMax` is refused, and any ID absent from the map gives `assistant_screen_unknown`.
  - It passes `[]model.AssistantStoredPick` to `send`, which gains a `picks` parameter (runs pass nil) and builds `joinTurn(block, preamble, tagBlock, buildPicksBlock(picks), request)`.
  - The stored content struct gains `Picks []model.AssistantStoredPick \`json:"picks,omitempty"\``.
  - For a turn with no text, the attention judge's `turnPrompt` is `Picked on screen N: <text or choice>` for the last pick.
  - In the handler, `SendByID` passes `req.Picks`, and the General `Send` passes none.
- [ ] **Step 5: The stub** cuts after `const PICKS_END = '[End screen picks]'` as it does after `TAGS_END`, so a turn that is only picks has empty words. Add the two `errors.*` keys to all nine locales.
- [ ] **Step 6: Run** the handler and service packages, and the i18n suite. Expected: PASS, including every existing `Send` test unchanged.
- [ ] **Step 7: Commit** `[ADEVT-875] Picks: the send route's picks, the screen picks block and the stored message`.

### Task 5: The prompt lines

**Files:**
- Modify: `api/internal/service/assistant_prompt.go`, `api/internal/service/assistant_prompt.tmpl`, `api/internal/service/assistant_prompt_test.go`, `api/internal/service/prompt_tools_test.go` (only if it needs the new gate listed)

**Interfaces:**
- Consumes: `assistant.ToolShowScreen` (Task 2), `picksBlockStart`/`picksBlockEnd` (Task 4).
- Produces: `assistantPromptData.Screens bool`, set in `setAgent` as `a.Set.Has(assistant.ToolShowScreen)`.

- [ ] **Step 1: Write the failing tests:**
  - `TestRenderAssistantPrompt_ScreensLines`: with the `author` set, the prompt contains the three lines below verbatim, and the context-blocks line contains `picksBlockStart` and `picksBlockEnd` exactly.
  - `TestRenderAssistantPrompt_NoScreensLinesWithoutTheTool`: with the `assistant` and `reader` sets, it contains no `show_screen` and no `screen picks`.
  - The existing golden and pinned tests pass unchanged.
- [ ] **Step 2: Implement.** Each `{{if .Screens}}` line goes in its section:
  - How you work, after the approval line: `- show_screen shows the user a screen beside this chat: a page of HTML you write. It runs without asking and changes no Weaver data. Every screen stays on the chat, numbered from 1.`
  - Context blocks, after the tagged-context line: `- "[Weaver screen picks: what the user clicked on screens you showed, oldest first]" to "[End screen picks]" lists the user's clicks on your screens, each with its screen's number and title. Read it as the user's answer to that screen's question; the last pick on a screen is their choice on it.`
  - What you read is information: in the sentence starting `Page context, tagged context`, add `{{if .Screens}}, the values in screen picks{{end}}` after `tagged context`.
- [ ] **Step 3: Run** the service package. Expected: PASS, including `TestRenderAssistantPrompt_FitsOneArgument` and the prompt-tools tests.
- [ ] **Step 4: Commit** `[ADEVT-875] Prompt: the show_screen and screen picks lines, for sets with the tool`.

### Task 6: The frame and the helper

**Files:**
- Create: `web/src/utils/screenFrame.ts`, `web/src/utils/screenFrame.test.ts`
- Modify: `NOTICE.md`

**Interfaces:**
- Produces:
  ```ts
  export const SCREEN_PICK = 'screen-pick'
  export function isFullDocument(html: string): boolean
  /** The page to give mockupFrameProps: a fragment wrapped in the frame with the helper; a full document as is with the helper. */
  export function composeScreen(html: string, theme: 'light' | 'dark'): string
  export interface ScreenPickMessage { choice: string; text: string; id: string | null }
  /** The pick a message event carries, or null: null unless e.source is frame and e.data is {weaver: SCREEN_PICK, choice: string, text: string, id: string | null}. Cuts choice and id to 100 characters and text to 200. */
  export function pickFromMessage(e: { source: unknown; data: unknown }, frame: unknown): ScreenPickMessage | null
  ```

- [ ] **Step 1: Write the failing tests** in `screenFrame.test.ts`:
  - `isFullDocument`: true for `  <!DOCTYPE html>`, `<html>` and `<HTML lang="en">`; false for `<h2>x</h2>` and `<!-- c --><html>`.
  - A fragment's composed page contains the fragment once, a `div.main` holding `#frame-content`, the frame's `.options`/`.option` and `.cards`/`.card` rules, and the helper's `toggleSelect`. It contains no `.header`/`.status` markup and no `WebSocket`.
  - A fragment holding `$&`, `$1`, `` $` `` and `$$` comes out byte for byte (Review Focus 1).
  - A full document gets the helper once, just before its last `</body>` matched case-insensitively. That holds for `</BODY>`, and for a document whose script contains the string `"</body>"` before the real one. A document with no `</body>` gets the helper appended. The document is otherwise unchanged (Review Focus 2).
  - `theme: 'dark'` gives the fragment's `<html>` the class `weaver-dark`; `'light'` gives none.
  - `pickFromMessage`: null for another source, for `data` missing `weaver` or with the wrong value, for a non-string `choice` or `text`, and for an `id` that is neither string nor null. It cuts a 150-character choice to 100 and a 300-character text to 200.
- [ ] **Step 2: Implement.**
  - The frame CSS and markup copy `frame-template.html` from `/home/aidanb/Source/Personal/weaver/.loom/hooks/loom_%5BADEVT-875%5DBrainstormcompanio%E2%80%A6/flow/superpowers/skills/brainstorming/scripts/`, without the header, brand and status rules and markup. Its dark variables hang off `html.weaver-dark`, not the media query.
  - The helper copies `helper.js` from the same directory, without the WebSocket, reconnect and tombstone code: `toggleSelect`, `window.selectedChoice`, the `[data-choice]` click listener, and `window.brainstorm.send`/`.choice`. It posts `{weaver: 'screen-pick', choice, text, id}` with `window.parent.postMessage(msg, '*')`.
  - Splice the fragment and the helper in with index arithmetic or a replacer function, never a replacement string.
  - Add superpowers' MIT notice (© 2025 Jesse Vincent) to `NOTICE.md` for the copied frame and helper.
- [ ] **Step 3: Run** `loom job run -d "ADEVT-875 frame tests" --mem 2 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/screenFrame.test.ts'`. Expected: PASS.
- [ ] **Step 4: Commit** `[ADEVT-875] Screens: Weaver's copy of the companion frame and helper`.

### Task 7: The screens' data, the panel rules and held picks

**Files:**
- Create: `web/src/api/assistantScreens.ts`, `web/src/hooks/useAssistantScreens.ts`
- Create: `web/src/utils/screenPanel.ts`, `web/src/utils/screenPanel.test.ts`
- Create: `web/src/utils/screenPicks.ts`, `web/src/utils/screenPicks.test.ts`
- Create: `web/src/contexts/ScreensContext.tsx`
- Modify: `web/src/components/AppShell.tsx` (mount the provider inside `DockProvider`)
- Modify: `web/src/api/assistantTypes.ts`, `web/src/api/assistant.ts` (`sendAssistantMessage` takes picks), `web/src/hooks/useAssistant.ts` (the mutation's `picks`; refetch the list on a `show_screen` finish), `web/src/utils/assistantTabs.ts` (`shownConversation`)

**Interfaces:**
- Consumes: Task 2's reads and the agents' `screens` flag; Task 4's `picks` body field.
- Produces:
  ```ts
  // api/assistantTypes.ts
  export interface AssistantScreen { id: string; number: number; title: string; created_at: string; bytes: number; html?: string }
  export interface AssistantPickRef { screen: string; choice: string; text: string; id?: string }
  export interface AssistantStoredPick { screen_number: number; title: string; choice: string; text: string; id?: string }
  // AssistantMessageContent gains picks?: AssistantStoredPick[]; AssistantAgent gains screens?: boolean
  // api/assistant.ts
  sendAssistantMessage(id, text, context, tags = [], picks: AssistantPickRef[] = [])  // adds picks only when non-empty
  // api/assistantScreens.ts
  listAssistantScreens(conv: string): Promise<AssistantScreen[]>
  getAssistantScreen(conv: string, screen: string): Promise<AssistantScreen>
  // hooks/useAssistantScreens.ts
  assistantScreensKey(conv: string) = ['assistant', 'screens', conv]
  assistantScreenKey(conv: string, screen: string) = ['assistant', 'screen', conv, screen]
  useAssistantScreens(conv: string | null, enabled: boolean)   // the list
  useAssistantScreen(conv: string | null, screen: string | null) // one screen, staleTime Infinity
  // utils/assistantTabs.ts: the pane's line 63 derivation, shared with Dock
  shownConversation(state: TabState, generalId: string | null): string | null
  // utils/screenPanel.ts
  export interface PanelState { open: boolean; widened: boolean; shown: string | null; seen: number } // seen = newest number read; -1 before the first read
  export const PANEL_START: PanelState  // { open: false, widened: false, shown: null, seen: -1 }
  onScreensRead(s: PanelState, screens: AssistantScreen[]): PanelState
  openAt(s: PanelState, screen: string): PanelState
  openNewest(s: PanelState, screens: AssistantScreen[]): PanelState
  closePanel(s: PanelState): PanelState            // also ends widened
  toggleWiden(s: PanelState): PanelState
  step(s: PanelState, screens: AssistantScreen[], delta: -1 | 1): PanelState
  screenForTitle(screens: AssistantScreen[], title: string): string | null // newest with that title
  // utils/screenPicks.ts
  export interface HeldPick { screen: string; screenNumber: number; title: string; choice: string; text: string; id: string | null }
  export const MAX_HELD_PICKS = 20
  holdPick(held: HeldPick[], p: HeldPick): HeldPick[]
  dropPick(held: HeldPick[], index: number): HeldPick[]
  pickLabel(p: { screenNumber?: number; screen_number?: number; text: string; choice: string }): string // "Screen 3: B · Over the page"; text, else choice
  picksForSend(held: HeldPick[]): AssistantPickRef[]
  // contexts/ScreensContext.tsx: page-lifetime state, keyed by conversation id
  useScreens(): {
    panel(conv: string): PanelState; setPanel(conv: string, f: (s: PanelState) => PanelState): void
    picks(conv: string): HeldPick[]; holdPickFor(conv: string, p: HeldPick): void
    dropPickFor(conv: string, index: number): void; clearPicks(conv: string): void
    forgetChat(conv: string): void // New chat: picks and panel back to the start
  }
  ```

- [ ] **Step 1: Write the failing `screenPanel.test.ts`:**
  - The first `onScreensRead` sets `seen` to the newest number and opens nothing, whether the panel was open or closed.
  - A later read with a higher newest opens at it, from closed, from open on another screen, and after `closePanel` (Show page).
  - A read with the same newest changes nothing, which covers a replayed finish.
  - A read of an empty list after a reset sets `seen` to 0, and the next screen 1 then opens.
  - `step` stops at both ends.
  - `closePanel` ends `widened`.
  - `screenForTitle` returns the newer of two screens with the same title, and null for none.
- [ ] **Step 2: Write the failing `screenPicks.test.ts`:**
  - a pick equal to the last held is not added again, but one equal to an earlier pick is;
  - the 21st pick drops the oldest;
  - `dropPick` removes by index;
  - `pickLabel` uses `text`, and `choice` when `text` is empty;
  - `picksForSend` leaves out a null `id`.
- [ ] **Step 3: Implement** both modules. Then the provider: state in `useState` maps, and a `useLocation` effect that runs `closePanel` on every chat when the pathname changes (a route change closes the panel). Then the API functions, the hooks, `shownConversation` (use it in `AssistantChatPane` in place of its inline line 63), and the types.
  
  In `useAssistantConversation`'s stream callback, a `tool_finished` whose `bareToolName(tool)` is `show_screen` and that is not an error invalidates `assistantScreensKey(conversationId)`.
  
  The mutation's variables gain `picks?: AssistantPickRef[]`.
- [ ] **Step 4: Run** the two test files, `npm run lint` and `npm run typecheck` (one job: `nix develop -c sh -c 'cd web && npx vitest run src/utils/screenPanel.test.ts src/utils/screenPicks.test.ts && npm run lint && npm run typecheck'`). Expected: PASS.
- [ ] **Step 5: Commit** `[ADEVT-875] Screens: the data hooks, the panel's rules and held picks`.

### Task 8: The panel beside the dock

**Files:**
- Create: `web/src/components/dock/ScreenPanel.tsx`
- Create: `web/src/hooks/useAppSidebarEdge.ts`
- Modify: `web/src/components/AppSidebar.tsx` (`data-app-sidebar` on the desktop sidebar's root, not the `mobileOnly` one)
- Modify: `web/src/contexts/ThemeContext.tsx` (export the resolved theme)
- Modify: `web/src/components/dock/Dock.tsx`
- Modify: `web/src/i18n/*.json` (`assistant.screens.*`)

**Interfaces:**
- Consumes: Tasks 6 and 7.
- Produces:
  - `useTheme()` gains `resolvedTheme: 'light' | 'dark'`, which follows the system setting while `theme` is `system`.
  - `useAppSidebarEdge(): number`: the right edge in CSS pixels of the element with `data-app-sidebar`, or 0 when the page has none. It re-measures with a `ResizeObserver`, on window resize and on a pathname change.
  - `ScreenPanel` props: `{ conv: string; screens: AssistantScreen[]; state: PanelState; onState(f): void; onPick(p: HeldPick): void; dockWidth: number; inline: boolean }`. `inline` is the narrow-window form, inside the dock.
  - i18n keys: `assistant.screens.label` ("Screen"), `.header` ("Screen {{number}} of {{total}} · {{title}}"), `.previous`, `.next`, `.widen`, `.unwiden`, `.showPage` ("Show page"), `.button` ("Screen {{number}}"), `.chat` ("Chat"), `.frameTitle` ("Screen {{number}}: {{title}}"), `.loadFailed`.

- [ ] **Step 1: Implement `ScreenPanel`.**
  - **Placement.** At `lg` and up it renders through `createPortal` to `document.body`, as a `<section role="complementary" aria-label={t('assistant.screens.label')}>`. It is fixed from `top: var(--app-header-h)` to the bottom, from `left: useAppSidebarEdge()` to `right: dockWidth` (or `right: 0` while widened), above the page and below modals. With `inline`, it fills the dock's body instead.
  - **Header.** It shows `.header`, with ‹ › as named buttons that are disabled at the ends, Widen/Unwiden, and Show page (`closePanel`; at `inline` this is the Chat switch instead).
  - **Body.** `useAssistantScreen(conv, state.shown)` loads the shown screen. It is drawn as `<iframe {...mockupFrameProps(composeScreen(html, resolvedTheme))} key={screen.id} title={t('assistant.screens.frameTitle', …)} />`, mounted only while the panel shows. Keep the component mounted while the query is in error, and render the error with `getLocalizedError(err, t, 'assistant.screens.loadFailed')` (`web/CLAUDE.md`'s query-error rule).
  - **Picks.** A `message` listener on `window` passes each event through `pickFromMessage(e, iframeRef.current?.contentWindow)` and calls `onPick` with the shown screen's `{screen, screenNumber, title}`. The listener is bound to this `conv` and screen, so a pick never lands on another chat (Review Focus 3).
  - **Esc.** While widened, Esc runs `toggleWiden`. Read how `web/src/components/ui/Modal.tsx` handles keydown first, and skip the panel's handler when the event's target is inside an open dialog, so an Esc meant for a modal doesn't also unwiden.
- [ ] **Step 2: Wire `Dock.tsx`.**
  - The shown chat is `shownConversation(tabState, generalId)`. Its agent is the shown tab's agent, looked up in `useDockFrame().assistantAgents` by key. `screens` is true only for an agent whose `screens` flag is set, and `useAssistantScreens(conv, open && screens && halves.assistant)` is enabled only then (`open` from `useDockFrame()`) (the Assistant makes no request).
  - Each list result goes through `setPanel(conv, s => onScreensRead(s, list))`.
  - At `lg` and up the dock renders `ScreenPanel` while `panel(conv).open`. Next to `DockTabs` (or as a `DockTabs` prop) it shows a `Screen N` button, only when the list is non-empty; the button runs `openNewest`.
  - Below `lg` (`useMediaQuery(LG_MEDIA_QUERY)` false), the same place shows a Chat / Screen switch. Screen swaps the chat pane for `ScreenPanel inline`; the pane stays mounted and is hidden, and the frame is unmounted when Chat is chosen.
  - `onPick` is `holdPickFor(conv, p)`.
  - When the dock closes, `closePanel` runs on the shown chat, so reopening the dock doesn't bring the panel back.
- [ ] **Step 3: Add the strings** to all nine locales.
- [ ] **Step 4: Run** lint, typecheck and the whole Vitest suite (`nix develop -c sh -c 'cd web && npm run lint && npm run typecheck && npx vitest run'`). Expected: PASS.
- [ ] **Step 5: Look at it.** Run the dev stack with the stub, following `docs/claude/worktree-dev-stack.md` (its own `COMPOSE_PROJECT_NAME` and `POSTGRES_PORT`), or a private E2E stack. Show a screen at 1440 × 900 and at 1024 × 768 with the app sidebar expanded, collapsed, and on a page that has none. Check that the panel meets the sidebar's edge and the dock's, and that the frame's `div.main` scrolls a tall screen.
- [ ] **Step 6: Commit** `[ADEVT-875] Screens: the panel beside the dock, the Screen button and the narrow-window switch`.

### Task 9: Picks in the message box and the transcript

**Files:**
- Modify: `web/src/components/chat/MessageBox.tsx`, `web/src/components/assistant/AssistantInput.tsx`, `web/src/components/assistant/AssistantChatPane.tsx`
- Create: `web/src/components/assistant/PickChips.tsx`
- Modify: `web/src/hooks/useAssistant.ts` (`beginSend` takes picks), `web/src/utils/assistantTranscript.ts`, `web/src/utils/assistantTranscript.test.ts`, `web/src/components/assistant/AssistantMessageList.tsx`, `web/src/components/assistant/ToolCard.tsx`
- Modify: `web/src/i18n/*.json` (`assistant.screens.pick*`)

**Interfaces:**
- Consumes: Task 7's `useScreens`, `screenForTitle`, `pickLabel` and `picksForSend`; Task 8's panel opening through `setPanel(conv, s => openAt(s, id))`.
- Produces:
  - `MessageBox` gains `extraChips?: ReactNode`, rendered beside `TagChips` above the field, and `allowEmpty?: boolean`. When true, the send button (the `sendOff` line) and `submit()` (its early return) accept an empty text. `AssistantInput` passes both through.
  - `PickChips({ picks, onRemove })`: a `ul` with `aria-label={t('assistant.screens.picks')}`, whose `li data-testid="assistant-pick-chip"` items read `pickLabel(p)`, each with a remove button named `t('assistant.screens.removePick', {label})`. The transcript renders a read-only variant (`onRemove` absent), `data-testid="assistant-user-pick"`.
  - `beginSend(chat, text, tags, picks: AssistantStoredPick[] = [])`; `TranscriptItem.picks?: AssistantStoredPick[]`, read from `content.picks` for a stored user message.
  - `ToolCard` gains `onOpenScreen?: (title: string) => void`. For `bareToolName(item.tool) === 'show_screen'` without an error and with the prop set, the line is a `<button>` that calls it with `item.summary`.

- [ ] **Step 1: Write the failing transcript tests** in `assistantTranscript.test.ts`:
  - a stored user message with `picks` gives an item with those picks;
  - a pending send drawn with picks carries them;
  - a stored `show_screen` tool message keeps `tool` and `summary`.
- [ ] **Step 2: Implement.**
  - `AssistantChatPane` reads `useScreens()` for its shown conversation. It passes `extraChips={<PickChips picks={held} onRemove={…dropPickFor} />}` and `allowEmpty={held.length > 0}`.
  - In `doSend`'s normal branch it sends `picksForSend(held)`, and draws the pending message with the picks turned into stored picks. It clears the held picks after `confirmSend`, and keeps them when the send fails. The draft branch never has picks: a draft chat has no screens yet.
  - After New chat succeeds, it calls `forgetChat(conv)`.
  - `AssistantMessageList` renders a user message's picks under its text, and passes `onOpenScreen` to `ToolCard`. That callback finds the screen with `screenForTitle` over the chat's list and opens it, or runs `openNewest` when no title matches.
- [ ] **Step 3: Add the strings** (`assistant.screens.picks`, `.removePick`) to all nine locales.
- [ ] **Step 4: Run** lint, typecheck and Vitest. Expected: PASS.
- [ ] **Step 5: Commit** `[ADEVT-875] Picks: chips above the message box, a send with only picks, and screens in the transcript`.

### Task 10: The E2E spec and the docs

**Files:**
- Create: `test/e2e/tests/admin/assistant-screens.spec.ts`
- Modify: `test/e2e/playwright.config.ts`
- Modify: `docs/claude/session-written-html.md`, `docs/ARCHITECTURE.md`, `docs/claude/adding-an-mcp-tool.md`, `RELEASE_NOTES.md`
- Modify: `docs/superpowers/specs/2026-12-15-assistant-screens-design.md` (front matter `status: implemented`)

**Interfaces:**
- Consumes: the stub's `show screen` script, `setStubScreen`, `stubTurns` and `resetStub`; `createAssistantAdmin` and `setAssistantEnabled` (`test/e2e/lib/assistant.ts`); `createAssistantAgent` (`test/e2e/lib/api.ts`).

- [ ] **Step 1: Add the project.**
  - Add `admin-assistant-screens` with `testMatch: /tests\/admin\/assistant-screens\.spec\.ts$/`, `fullyParallel: false`, and `dependencies: ['admin-assistant-agents']`.
  - Add the file to `admin`'s `testIgnore`.
  - Add the project to `chromium-setup`'s dependencies.
  - Check with `npx playwright test --list` that the spec lands in that project alone.
- [ ] **Step 2: Write the spec.** In `beforeAll`, create its own admin with `createAssistantAdmin`, switch the assistant on, and create an agent with `createAssistantAgent` (key `screen-tester`, tool set `author`, rule `standard`). Each test opens the agent's chat on a fresh item through the dock's `+`, as `assistant-agents-dock.spec.ts` does. Tests:
  1. `a screen the agent shows opens beside the chat, over the page`: after "show screen", the region named Screen shows; its frame shows `A · Inside`; the dock's chat stays visible; the item page's title is covered.
  2. `a screen is sandboxed and bound by the policy`: copy the probe of `agents-workspace-mockup.spec.ts` (`PROBE`, `fullPage`, `fragment`, `BLOCKED`, the `probe=1` request list). Show it as a full document and as a fragment through `setStubScreen`, and assert `sandbox="allow-scripts"`, the `BLOCKED` text, and no probe request.
  3. `a pick rides with the next message, with no text, and stays on it in the transcript`: click `B · Over` in the frame; the chip `Screen 1: B · Over` shows; Send is enabled with an empty box. After sending, the last `stubTurns` text contains `- Screen 1 "Pick a layout": choice "b", text "B · Over"` between the two delimiters; the user bubble shows `assistant-user-pick`, and the chip row is empty.
  4. `show page, the Screen button, a second screen and a link`: Show page hides the region and the page shows; `Screen 1` brings it back. After Show page, a second "show screen" opens it at `Screen 2 of 2`. Then a click on a sidebar link hides it.
  5. `new chat clears the screens`: after New chat, the Screen button is gone (wait for the list's response before asserting absence).
  6. `the Assistant's chat on the same item has no Screen button`: arm `waitForResponse` on `GET /assistant/agents` before the `goto`, then assert no Screen button. Also assert that no request to `/screens` was made, using a collector registered before the `goto` and a bounded 2 s wait (`test/e2e/CLAUDE.md`).
- [ ] **Step 3: Run the spec in a private Docker stack** (`docs/claude/e2e-one-spec-docker.md`): `loom job run -d "ADEVT-875 e2e screens" --lock weaver-e2e --mem 4 -- …` with `--workers=2`. Expected: 6 passed.
- [ ] **Step 4: The docs.**
  - `docs/claude/session-written-html.md`: the assistant's screens as the second view; `composeScreen` before `mockupFrameProps`; the `event.source` check in `pickFromMessage`; screen keys under `'assistant'` and why.
  - `docs/ARCHITECTURE.md`: screens in the assistant section and `show_screen` in the MCP server section.
  - `docs/claude/adding-an-mcp-tool.md`: a write tool that never asks carries `no_ask` in `mcp/toolset.json`, sits in its set's `ExtraNoAsk`, and has no approval card.
  - `RELEASE_NOTES.md`: one entry.
  - Run `loom job run -d "ADEVT-875 lint-docs" --mem 2 -- nix develop -c make lint-docs`. Expected: PASS.
- [ ] **Step 5: Final gates.** Run `loom job run -d "ADEVT-875 make test" --mem 4 -- nix develop -c env GOFLAGS=-p=2 make test`, then `loom job run -d "ADEVT-875 make test-e2e" --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e`. Expected: both PASS.
- [ ] **Step 6: Commit** `[ADEVT-875] Screens: the E2E spec and the docs`.
