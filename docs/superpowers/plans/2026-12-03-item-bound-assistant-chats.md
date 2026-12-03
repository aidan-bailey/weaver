# Item-bound Assistant Chats Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Give the AI assistant panel a General tab plus one private chat per work item per user, each with its own history, `claude` process and pinned item context.

**Architecture:** `assistant_conversations` gains its own `id` (General's id = the user's id, so v1 rows, live processes and runner work dirs carry over) and an optional `work_item_id`; messages key on `conversation_id`. The runner's conversation key becomes the conversation id (rename only). `AssistantService` keys all live state by conversation id, adds item conversations, a 4-live-chats-per-user cap and close; new `/assistant/conversations/…` routes sit beside the unchanged v1 routes. The panel gains a tab strip driven by a pure tab-state helper.

**Tech Stack:** Go (chi, database/sql, Postgres 16), React + TanStack Query + i18next, Vitest, Playwright, Node stub runner.

**Spec:** `docs/superpowers/specs/2026-12-03-item-bound-assistant-chats-design.md` (read it; this plan argues from it).

## Global Constraints

- Commit messages start with `[ADEVT-92]`. Never add a `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it). Stage by path; never `git add -A`/`.`, never `git commit -a`.
- Go commands run with the pinned toolchain through loom's queue, from the worktree root: `loom job run -d "<what>" -- nix develop -c sh -c 'cd api && go test ./internal/<pkg>/... -race -run <Name>'`. Frontend: `loom job run -d "<what>" -- nix develop -c sh -c 'cd web && npx vitest run <file>'`, lint/typecheck `… 'cd web && npm run lint && npm run typecheck'`.
- `handler → service → repository`; interfaces the service consumes are declared in `service`.
- Wrap errors with context (`fmt.Errorf("…: %w", err)`); user-facing errors are `model.NewKeyedError(sentinel, "snake_key", "english", params)` sent through `writeErrorFromService`; every new `errors.<key>` and UI string goes into `web/src/i18n/en.json` **and** `ar, de, es, fr, ja, ko, pt, zh` (translated, not English copies; `web/src/i18n/i18n.test.ts` enforces).
- No breaking API change: `GET/DELETE /api/v1/assistant/conversation`, `POST …/conversation/messages`, `GET …/conversation/stream`, `POST …/conversation/approvals/{approvalId}` keep meaning "the caller's General chat".
- Items are addressed by namespace slug + project key + item number in the API, never by work item UUID.
- A change to `assistant.LiveConversation`/`assistant.Event` goes in the same commit as `test/e2e/stubs/assistant/server.mjs` and `web/src/api/assistantTypes.ts` where they mirror it.
- Times stored and sent in UTC.
- Live-chat cap: **4** per user (`assistantMaxLiveChats = 4`).
- New error keys exactly: `assistant_conversation_not_found` (404), `assistant_too_many_chats` (409), `assistant_general_not_closable` (400).
- Web unit tests only for pure modules, which must not import `@/api/client`; destructive confirms use `<Modal>`, never `window.confirm()`; no native `title` tooltips.

## Review Focus

1. **Another user's conversation id** sent to any `/conversations/{id}/…` route: must answer 404 `assistant_conversation_not_found`, never data or 403. (Task 4 handler tests.)
2. **Sending on General while the cap lock is taken** — General's conversation id equals the user id, so a per-conversation lock map shared with the per-user cap lock deadlocks on the first General send. (Task 3 test `TestAssistantSend_GeneralAtCapDoesNotDeadlock`.)
3. **Two first-sends from different tabs at the cap at the same moment** must not both start a fifth process nor stop each other. (Task 3 test `TestAssistantSend_ConcurrentCapSends`.)
4. **Page context posted to an item chat** (a stale client, or a hand-written request) must be ignored; the preamble names only the bound item. (Task 3 test `TestAssistantSend_ItemChatIgnoresPageContext`.)
5. **Closing the tab of the item page you are on** must not bring the tab straight back on the next tab-list refetch; only a new navigation to the item reopens it. (Task 5 Vitest `closing the tab of the current item keeps it closed until the route changes`.)

---

### Task 1: Schema, model and repository keyed by conversation

**Files:**
- Create: `api/internal/database/migrations/000070_assistant_item_conversations.up.sql`, `…000070_assistant_item_conversations.down.sql` (create the pair with `make migrate-new name=assistant_item_conversations`; if it doesn't produce 000070, use what it produces)
- Modify: `api/internal/model/assistant.go`
- Modify: `api/internal/repository/assistant.go`
- Create: `api/internal/repository/assistant_test.go`

**Interfaces:**
- Produces (model):
  ```go
  type AssistantConversation struct {
      ID, UserID      uuid.UUID
      WorkItemID      *uuid.UUID // nil = General
      ClaudeSessionID *string
      APIKeyID        *uuid.UUID
      RunnerEpoch     *string
      LastSeq         int64
      ClosedAt        *time.Time
      LastActiveAt, CreatedAt, UpdatedAt time.Time
  }
  // AssistantItemRef is the work item a conversation is bound to.
  type AssistantItemRef struct {
      WorkItemID uuid.UUID
      Namespace  string // slug
      ProjectKey string
      Number     int
      Title      string
  }
  func (r AssistantItemRef) DisplayID() string // "KEY-N"
  // AssistantItemConversation is an open item conversation with its item, for the tab list.
  type AssistantItemConversation struct {
      Conversation AssistantConversation
      Item         AssistantItemRef
  }
  // AssistantItemLookup is how a client names an item (never by UUID).
  type AssistantItemLookup struct {
      Namespace  string `json:"namespace"`
      ProjectKey string `json:"project_key"`
      ItemNumber int    `json:"item_number"`
  }
  ```
  `AssistantMessage` gains `ConversationID uuid.UUID \`json:"-"\`` (keeps `UserID`).
- Produces (repository methods on `*AssistantRepository`, all conversation-keyed; `id` is the conversation id):
  `GetConversation(ctx, id) (*model.AssistantConversation, error)` (ErrNotFound) ·
  `EnsureGeneral(ctx, userID) (*model.AssistantConversation, error)` (inserts `id = user_id, work_item_id NULL` on conflict do nothing; replaces `EnsureConversation`) ·
  `GetItemConversation(ctx, userID, workItemID) (*model.AssistantConversation, error)` (ErrNotFound) ·
  `EnsureItemConversation(ctx, userID, workItemID) (*model.AssistantConversation, error)` (new id `uuid.New()`; idempotent; clears `closed_at`) ·
  `ListOpenItemConversations(ctx, userID) ([]model.AssistantItemConversation, error)` ·
  `GetItemRef(ctx, conversationID) (*model.AssistantItemRef, error)` (ErrNotFound when the item is soft-deleted or the conversation is General) ·
  `ListUserConversationIDs(ctx, userID) ([]uuid.UUID, error)` ·
  `SetClosed(ctx, id, closed bool) error` · `Touch(ctx, id) error` (sets `last_active_at = now()`) ·
  `SetAPIKey(ctx, id, keyID *uuid.UUID) error` · `ClearAPIKey(ctx, id, keyID uuid.UUID) error` · `SetSession(ctx, id, sessionID string) error` · `SetProgress(ctx, id, epoch string, lastSeq int64) error` · `ListWithKeys(ctx) ([]model.AssistantConversation, error)` · `ResetConversation(ctx, id) error` · `AppendMessage(ctx, m) error` (writes `conversation_id` and `user_id`) · `SetApprovalOutcome(ctx, conversationID, approvalID, outcome string) error` · `ListMessages(ctx, conversationID, before *uuid.UUID, limit int) ([]model.AssistantMessage, error)`.

The service won't compile against the renamed methods until Task 3; this task builds and tests only `./internal/model/... ./internal/repository/...`.

- [ ] **Step 1: Write the migration pair.** Up, in this order: add `assistant_conversations.id UUID`, `UPDATE … SET id = user_id`, `SET NOT NULL`, drop the PK on `user_id`, add PK on `id`; add `work_item_id UUID NULL REFERENCES work_items(id) ON DELETE CASCADE`, `closed_at TIMESTAMPTZ NULL`, `last_active_at TIMESTAMPTZ NOT NULL DEFAULT now()`; `ALTER TABLE … ADD CONSTRAINT uq_assistant_conversations_user_item UNIQUE NULLS NOT DISTINCT (user_id, work_item_id)`. `assistant_messages`: add `conversation_id UUID`, backfill `= user_id`, `SET NOT NULL`, FK to `assistant_conversations(id) ON DELETE CASCADE`, `CREATE INDEX idx_assistant_messages_conversation ON assistant_messages (conversation_id, id)`, drop `idx_assistant_messages_user`. Update the table comment to "one General conversation per user plus one per work item". Down: `DELETE FROM assistant_conversations WHERE work_item_id IS NOT NULL` (cascades messages), then reverse each step (restore `idx_assistant_messages_user`, PK on `user_id`).

- [ ] **Step 2: Write failing query-shape tests** in `api/internal/repository/assistant_test.go` (no Go test reaches Postgres here; follow `loom_session_test.go`). Pull each query used by `ListOpenItemConversations`, `GetItemRef`, `EnsureItemConversation` and `ListMessages` into a package-level `const` and pin:
  ```go
  func TestListOpenItemConversationsQuery_Shape(t *testing.T) // contains: "c.user_id = $1", "c.work_item_id IS NOT NULL", "c.closed_at IS NULL", "wi.deleted_at IS NULL", "JOIN projects p ON p.id = wi.project_id", "JOIN namespaces n ON n.id = p.namespace_id", "ORDER BY c.created_at"
  func TestGetItemRefQuery_Shape(t *testing.T)                // contains: "c.id = $1", "wi.deleted_at IS NULL"
  func TestEnsureItemConversationQuery_Shape(t *testing.T)    // contains: "ON CONFLICT (user_id, work_item_id)", "closed_at = NULL"
  func TestListMessagesQuery_Shape(t *testing.T)              // contains: "conversation_id = $1"; lacks "user_id = $1"
  func TestAssistantItemRef_DisplayID(t *testing.T)           // in model package test: {ProjectKey:"ADEVT", Number:92} → "ADEVT-92"
  ```
  Check the actual namespace table/column names (`namespaces`, `projects.namespace_id`) against `api/internal/database/migrations/` before pinning them.

- [ ] **Step 3: Run them to see them fail.** `loom job run -d "assistant repo shape" -- nix develop -c sh -c 'cd api && go test ./internal/repository/ ./internal/model/ -run "Assistant|ItemConversation|ItemRef|ListMessagesQuery" -race'` → FAIL (undefined consts/methods).

- [ ] **Step 4: Implement the model and repository** with the signatures above. `scanAssistantConversation` reads the new columns, all times `.UTC()`. `EnsureItemConversation` is one `INSERT … ON CONFLICT (user_id, work_item_id) DO UPDATE SET closed_at = NULL, updated_at = now() RETURNING <columns>` (the `DO UPDATE` makes `RETURNING` yield the existing row).

- [ ] **Step 5: Run the tests** (same command) → PASS. Also `go vet ./internal/repository/ ./internal/model/`.

- [ ] **Step 6: Commit** the migration pair, `api/internal/model/assistant.go`, `api/internal/model/assistant_test.go` if created, `api/internal/repository/assistant.go`, `api/internal/repository/assistant_test.go`: `[ADEVT-92] Key assistant conversations by id, with item conversations`.

---

### Task 2: Runner, client and stub keyed by conversation id

**Files:**
- Modify: `api/internal/assistant/types.go` (`LiveConversation`)
- Modify: `api/internal/assistant/client.go` (parameter names, `convPath`)
- Modify: `api/internal/assistant/runner/manager.go`, `server.go`, `args.go`, `approve.go` (rename user → conversation; behaviour unchanged)
- Modify: `api/internal/assistant/runner/*_test.go`, `api/internal/assistant/client_test.go`
- Modify: `test/e2e/stubs/assistant/server.mjs`, `test/e2e/lib/assistant.ts`, `test/e2e/tests/admin/assistant.spec.ts` (the `adminTurns` filter only)

**Interfaces:**
- Produces: `type LiveConversation struct { ConversationID uuid.UUID \`json:"conversation_id"\`; LastSeq int64 \`json:"last_seq"\`; TurnInFlight bool \`json:"turn_in_flight"\` }`. Client methods keep their shapes with the parameter renamed: `SendTurn(ctx, conv uuid.UUID, req TurnRequest)`, `Answer(ctx, conv, approvalID, a)`, `Stop(ctx, conv)`, `Events(ctx, conv, after, fn)`. Runner: `Manager.Send/Subscribe/Answer/RequestApproval/Stop` take `conv uuid.UUID`; work dir `filepath.Join(WorkRoot, conv.String())`; the chi param becomes `{conv}`; `args.go`'s `UserID` field → `ConversationID` (env `ASSISTANT_CONVERSATION` unchanged).
- Produces (stub): turns recorded as `{ conversation_id, text, system_prompt, namespace, resume_session_id, key_email }`; `GET /v1/conversations` lists `{ conversation_id, last_seq, turn_in_flight }`. `StubTurn.user_id` → `conversation_id` in `test/e2e/lib/assistant.ts`.

- [ ] **Step 1: Write the failing test** `TestManager_TwoConversationsRunAtOnce` in `api/internal/assistant/runner/manager_test.go`, using the existing fake-claude helpers: send a turn on conversation A and on conversation B before either finishes; assert both appear in `Live()` with `TurnInFlight` true, each fake process's cwd is `WorkRoot/<its id>`, and each subscriber receives only its own conversation's events.
- [ ] **Step 2: Run it** — `loom job run -d "runner two convs" -- nix develop -c sh -c 'cd api && go test ./internal/assistant/... -race -run TwoConversations'` → FAIL (compile: `ConversationID` undefined) or behaviour failure.
- [ ] **Step 3: Rename** through the runner, client and types; update existing tests' field names (`UserID` → `ConversationID`). Update the stub's map key and JSON names, `StubTurn`, and change `adminTurns` in `assistant.spec.ts` to filter by `t.key_email === specAdmin().email` (item chats will have other conversation ids). Update comments that say "per user" to "per conversation".
- [ ] **Step 4: Run** `… 'cd api && go test ./internal/assistant/... -race'` → PASS; `node --check test/e2e/stubs/assistant/server.mjs` → no output.
- [ ] **Step 5: Commit** the listed files: `[ADEVT-92] Key the assistant runner by conversation id`.

---

### Task 3: Service — per-conversation state, item conversations, cap, close

**Files:**
- Modify: `api/internal/service/assistant.go`, `assistant_hub.go`, `assistant_prompt.go`, `assistant_prompt.tmpl`, `assistant_preamble.go`
- Modify: `api/internal/service/assistant_test.go`, `assistant_prompt_test.go` (mocks and existing tests to the new signatures)
- Modify: `api/cmd/server/main.go`, `api/cmd/worker/main.go` (wire the two new deps)

**Interfaces:**
- Consumes: Task 1 repository methods (declare them on `AssistantRepo` in `service`), Task 2 `LiveConversation.ConversationID`.
- Produces:
  ```go
  // new deps on AssistantDeps
  Namespaces AssistantNamespaces // GetBySlug(ctx, slug string) (*model.Namespace, error)
  WorkItems  AssistantWorkItems  // GetByProjectAndNumber(ctx, projectID uuid.UUID, n int) (*model.WorkItem, error)

  type AssistantTabItem struct {
      Namespace  string `json:"namespace"`
      ProjectKey string `json:"project_key"`
      Number     int    `json:"number"`
      DisplayID  string `json:"display_id"`
      Title      string `json:"title"`
  }
  type AssistantTabView struct {
      ID               uuid.UUID         `json:"id"`
      Kind             string            `json:"kind"` // "general" | "item"
      Item             *AssistantTabItem `json:"item,omitempty"`
      TurnInFlight     bool              `json:"turn_in_flight"`
      AwaitingApproval bool              `json:"awaiting_approval"`
      LastActiveAt     time.Time         `json:"last_active_at"`
  }

  func (s *AssistantService) GeneralID(info *model.AuthInfo) uuid.UUID // = info.UserID
  func (s *AssistantService) Conversation(ctx, info, conv uuid.UUID, before *uuid.UUID, limit int) (*AssistantConversationView, error)
  func (s *AssistantService) Send(ctx, info, conv uuid.UUID, text string, pc *model.AssistantPageContext) (*model.AssistantMessage, error)
  func (s *AssistantService) Answer(ctx, info, conv uuid.UUID, approvalID string, a assistant.ApprovalAnswer) error
  func (s *AssistantService) NewChat(ctx, info, conv uuid.UUID) error
  func (s *AssistantService) Subscribe(ctx, info, conv uuid.UUID, after int64) ([]assistant.Event, <-chan assistant.Event, func(), error)
  func (s *AssistantService) ListConversations(ctx, info) ([]AssistantTabView, error) // General first, then open item conversations
  func (s *AssistantService) OpenItemConversation(ctx, info, ref model.AssistantItemLookup, create bool) (*AssistantTabView, error)
  func (s *AssistantService) CloseConversation(ctx, info, conv uuid.UUID) error
  ```
  Keyed errors: `errAssistantConversationNotFound = model.NewKeyedError(model.ErrNotFound, "assistant_conversation_not_found", "no such assistant conversation", nil)`, `errAssistantTooManyChats = model.NewKeyedError(model.ErrConflict, "assistant_too_many_chats", "close or finish another assistant chat first", map[string]string{"max": "4"})`, `errAssistantGeneralNotClosable = model.NewKeyedError(model.ErrValidation, "assistant_general_not_closable", "the general assistant chat cannot be closed", nil)`.

Rules the code must follow (decisions, not bodies):
- **Resolve first.** Every public method except `Status` and `ListConversations` calls `gate`, then resolves `conv`: `conv == info.UserID` → `EnsureGeneral` (Send) or `GetConversation` tolerating ErrNotFound as an empty General (reads); otherwise `GetConversation` and require `row.UserID == info.UserID`, else `errAssistantConversationNotFound`. Also not found: an item conversation whose `GetItemRef` is ErrNotFound (item deleted).
- **Two lock maps.** `convLocks map[uuid.UUID]*sync.Mutex` (replaces `locks`, serialises Send/NewChat/Close/processGone per conversation) and a separate `capLocks map[uuid.UUID]*sync.Mutex` keyed by user. Order: conv lock, then cap lock; never the reverse. They must be different maps because General's conversation id equals the user id. `states`, `views` and the hub key by conversation id.
- **Cap** (in `Send`, only when the conversation needs a new process, under the cap lock): live ∩ `ListUserConversationIDs`; if this conversation isn't among them and the count ≥ 4, pick the one with the oldest `last_active_at` whose runner `TurnInFlight` is false and whose `states[id]` has no `turnInFlight` and no `pending`; `runner.Stop` it, `dropState` it, revoke its stored key. None eligible → `errAssistantTooManyChats` (release the claimed `turnInFlight`, mint nothing). `Touch(conv)` on every accepted send.
- **Item chats.** Ignore `pc`; build the context as `&model.AssistantPageContext{Namespace: ref.Namespace, ProjectKey: ref.ProjectKey, Page: "item", ItemNumber: ref.Number}` and feed it to the existing `preambleFor`; `TurnRequest.Namespace = ref.Namespace`. System prompt data gains `Item *assistantPromptItem{DisplayID, URL string}` (URL from `weburl.WorkItem`); the template adds, only when `.Item` is set: `This conversation is about work item {{.Item.DisplayID}} ({{.Item.URL}}). Every message's page-context block names that item, whatever page the user has open. "This", "it" and "the item" mean that work item unless the user says otherwise.`
- **OpenItemConversation.** Resolve the lookup: `Namespaces.GetBySlug` → `model.ContextWithNamespaceID(ctx, ns.ID)` → `Projects.GetByKey` → `WorkItems.GetByProjectAndNumber`; any ErrNotFound → `errAssistantConversationNotFound`. `create` → `EnsureItemConversation`; else `GetItemConversation` (ErrNotFound → not found) then `SetClosed(id, false)` if it was closed.
- **Close.** General → `errAssistantGeneralNotClosable`. Otherwise, under its conv lock: take the ids of `states[id].pending`, `dropState`, `runner.Stop` (ignore `assistant.ErrNoConversation`), `SetApprovalOutcome(id, approvalID, assistant.OutcomeCancelled)` for each taken id (the stopped consumer will never record them, and the kept history must not show live Approve buttons), revoke the stored key, `SetClosed(id, true)`, `hub.reset(id)`.
- **Tab view.** `TurnInFlight`/`AwaitingApproval` from `states[id]` (`turnInFlight`, `len(pending) > 0`); General appears even with no row (`LastActiveAt` zero).
- `ResumeConsumers`, `StopAll`, `Sweep`, `isLive`, `processGone`, `revokeStored`, `mintKey` (still minted for `row.UserID`) all key by conversation id.

- [ ] **Step 1: Update the mocks and existing tests** in `assistant_test.go` to the new repo interface and method signatures (General tests pass `info.UserID` as `conv`). Run them once to see compile errors only from the service, not the tests.
- [ ] **Step 2: Write the failing tests** (mock repo + `httptest`-free fake runner already in the file):
  ```go
  TestAssistantSend_ItemChatIgnoresPageContext   // item conv; pc{Project:"OTHER",Page:"board"} → runner got text containing "ADEVT-92" and not "OTHER"; TurnRequest.Namespace == item's namespace; SystemPrompt contains "This conversation is about work item ADEVT-92"
  TestAssistantSend_GeneralKeepsPageContext      // General with pc → preamble from pc, prompt lacks "This conversation is about"
  TestAssistantSend_CapStopsLeastRecentIdleChat  // 4 live item convs, one in flight, oldest idle = C → send on a 5th stops C (runner.Stop(C)), revokes C's key, starts the new one
  TestAssistantSend_CapAllBusy                   // 4 live, all in flight → errors.Is(err, model.ErrConflict) with key "assistant_too_many_chats"; no key minted; conv not left turnInFlight
  TestAssistantSend_GeneralAtCapDoesNotDeadlock  // General needs a process, user at cap with an idle chat → returns within 2s
  TestAssistantSend_ConcurrentCapSends           // 3 live idle + two goroutines sending first turns on two new convs → exactly one older chat stopped, runner holds ≤ 4 for the user
  TestAssistantSend_TwoChatsInFlight             // turns on A and B both accepted; Conversation(B) shows TurnInFlight while A is in flight
  TestAssistantConversation_OtherUsersConversation // conv owned by user X, caller Y → errAssistantConversationNotFound (also for Send, Answer, NewChat, Subscribe, Close)
  TestAssistantNewChat_ItemClearsOnlyThatChat    // ResetConversation called with the item's id only; row kept
  TestAssistantOpenItem_NoCreateNotFound         // create=false, no row → not found; create=true twice → same id
  TestAssistantOpenItem_UnknownItem              // GetByProjectAndNumber ErrNotFound → not found
  TestAssistantOpenItem_ReopensClosed            // closed row, create=false → SetClosed(id,false)
  TestAssistantClose_StopsAndRevokes             // live conv with a pending approval → runner.Stop(id), key revoked, SetApprovalOutcome(id, "ap-1", "cancelled"), SetClosed(id,true)
  TestAssistantClose_General                     // → key "assistant_general_not_closable"
  TestAssistantListConversations_FlagsAndOrder   // General first; item with pending approval → AwaitingApproval true; in-flight → TurnInFlight true
  ```
- [ ] **Step 3: Run them** — `loom job run -d "assistant service" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -race -run "Assistant"'` → FAIL.
- [ ] **Step 4: Implement** per the rules above; add the two deps in `api/cmd/server/main.go` (`repository.NewNamespaceRepository(db)` is `namespaceRepo`; the work item repository already constructed there) and leave them nil in `api/cmd/worker/main.go` (the sweep never resolves items) — say so in a comment.
- [ ] **Step 5: Run** the service tests → PASS; then `… 'cd api && go build ./... && go vet ./internal/service/ ./cmd/...'` → no output; coverage `… 'cd api && go test ./internal/service/ -cover -run Assistant'` — the package stays ≥ 80%.
- [ ] **Step 6: Commit** the listed files: `[ADEVT-92] Run one assistant conversation per item, with a per-user cap`.

---

### Task 4: Handlers, routes and error keys

**Files:**
- Modify: `api/internal/handler/assistant.go`, `api/internal/handler/assistant_test.go`
- Modify: `web/src/i18n/{en,ar,de,es,fr,ja,ko,pt,zh}.json` (`errors.*` keys only)

**Interfaces:**
- Consumes: Task 3 service methods.
- Produces routes (mounted by the existing `Routes(r)`):
  ```
  GET    /conversation                          → Conversation(GeneralID)      (unchanged contract)
  DELETE /conversation                          → NewChat(GeneralID)
  POST   /conversation/messages                 → Send(GeneralID)
  GET    /conversation/stream                   → Subscribe(GeneralID)
  POST   /conversation/approvals/{approvalId}   → Answer(GeneralID)
  GET    /conversations                         → ListConversations           200 {data: AssistantTabView[]}
  POST   /conversations/items/open              → OpenItemConversation(create=false) 200 {data: AssistantTabView}
  POST   /conversations/items                   → OpenItemConversation(create=true)  200 {data: AssistantTabView}
  GET    /conversations/{conversationId}        → Conversation
  DELETE /conversations/{conversationId}        → NewChat                     204
  POST   /conversations/{conversationId}/messages → Send                      201
  GET    /conversations/{conversationId}/stream → Subscribe
  POST   /conversations/{conversationId}/approvals/{approvalId} → Answer      204
  POST   /conversations/{conversationId}/close  → CloseConversation           204
  ```
  Each existing handler body becomes a function taking the conversation id; the old route passes `h.svc.GeneralID(info)`, the new one parses `chi.URLParam(r, "conversationId")` (bad UUID → 400 `CodeValidationError`, "conversationId must be a conversation id"). Register `/conversations/items/open` and `/conversations/items` before `/conversations/{conversationId}`. `handleAssistantError` gains `case errors.Is(err, model.ErrNotFound): writeErrorFromService(w, http.StatusNotFound, CodeNotFound, err)` (check the code constant's name in `api/internal/handler/response.go`). The items body decodes `model.AssistantItemLookup` under `assistantMaxBody`; empty namespace/project key or `item_number <= 0` → 400.

- [ ] **Step 1: Write failing chi-wired handler tests** in `assistant_test.go` (existing fake runner + real service + mock repo pattern):
  ```go
  TestAssistantHandler_ListConversations         // 200, data[0].kind=="general", data[0].id==caller's user id
  TestAssistantHandler_OpenItemNotFound          // POST /conversations/items/open, no row → 404, error_key "assistant_conversation_not_found"
  TestAssistantHandler_CreateItemIdempotent      // POST /conversations/items twice → 200 both, same data.id, kind "item", item.display_id "ADEVT-92"
  TestAssistantHandler_ItemLookupValidation      // item_number 0 → 400
  TestAssistantHandler_OtherUsersConversation404 // GET/POST messages/DELETE/stream/close on another user's id → 404 each
  TestAssistantHandler_BadConversationID         // /conversations/not-a-uuid → 400
  TestAssistantHandler_SendToItem                // POST /conversations/{id}/messages {text, context:{project_key:"OTHER"}} → 201; runner text lacks "OTHER"
  TestAssistantHandler_TooManyChats              // at cap, all busy → 409 "assistant_too_many_chats"
  TestAssistantHandler_CloseGeneral              // POST /conversations/{userID}/close → 400 "assistant_general_not_closable"
  TestAssistantHandler_CloseItem                 // → 204, then GET /conversations lacks it
  TestAssistantHandler_LegacyRoutesHitGeneral    // POST /conversation/messages then GET /conversations/{userID} shows the message
  TestAssistantHandler_NonAdmin                  // a new route through the real RequireAdmin wrapper → 403 (mirror the existing non-admin test)
  ```
- [ ] **Step 2: Run** — `loom job run -d "assistant handlers" -- nix develop -c sh -c 'cd api && go test ./internal/handler/ -race -run AssistantHandler'` → FAIL.
- [ ] **Step 3: Implement** the routes and the error case; add `errors.assistant_conversation_not_found` ("That chat no longer exists."), `errors.assistant_too_many_chats` ("You have {{max}} assistant chats running. Wait for one to finish or close a tab, then try again."), `errors.assistant_general_not_closable` ("The General chat can't be closed.") to `en.json` and translated into every other locale.
- [ ] **Step 4: Run** the handler tests → PASS; `loom job run -d "i18n" -- nix develop -c sh -c 'cd web && npx vitest run src/i18n/i18n.test.ts'` → PASS.
- [ ] **Step 5: Commit** the listed files: `[ADEVT-92] Add assistant conversation routes`.

---

### Task 5: Frontend API client and tab-state helpers

**Files:**
- Modify: `web/src/api/assistantTypes.ts`, `web/src/api/assistant.ts`
- Create: `web/src/utils/assistantTabs.ts`, `web/src/utils/assistantTabs.test.ts`

**Interfaces:**
- Produces (types, mirroring Task 3/4):
  ```ts
  export interface AssistantItemRef { namespace: string; project_key: string; number: number }
  export interface AssistantTab {
    id: string; kind: 'general' | 'item'
    item?: AssistantItemRef & { display_id: string; title: string }
    turn_in_flight: boolean; awaiting_approval: boolean; last_active_at: string
  }
  ```
- Produces (API, new functions only; the existing five change in Task 6 with their callers): `listAssistantTabs(): Promise<AssistantTab[]>` (`GET /assistant/conversations`), `openItemConversation(ref: AssistantItemRef): Promise<AssistantTab | null>` (`POST …/conversations/items/open`; 404 → `null`), `createItemConversation(ref): Promise<AssistantTab>` (`POST …/conversations/items`), `closeAssistantConversation(id: string): Promise<void>` (`POST …/conversations/${id}/close`). Lookups send `{namespace, project_key, item_number: ref.number}`.
- Produces (pure, `assistantTabs.ts`, must not import `@/api/client`; import types with `import type`):
  ```ts
  export interface TabState {
    activeId: string | null        // conversation id; null = General
    draft: AssistantItemRef | null // item with no conversation yet
    beforeDraft: string | null     // activeId to return to when the draft goes away
  }
  export const initialTabState: TabState
  export function itemKey(ref: AssistantItemRef): string // `${namespace}/${project_key}-${number}`
  export function routeItem(pc: AssistantPageContext | null): AssistantItemRef | null // page 'item' with namespace, project_key, item_number
  export type RouteStep = { state: TabState; lookup: AssistantItemRef | null }
  export function onRouteChange(s: TabState, item: AssistantItemRef | null, tabs: AssistantTab[]): RouteStep
  export function onLookup(s: TabState, requested: AssistantItemRef, current: AssistantItemRef | null, found: AssistantTab | null): TabState
  export function onDraftCreated(s: TabState, tab: AssistantTab): TabState
  export function onClose(s: TabState, id: string): TabState
  export function onSelect(s: TabState, id: string | null): TabState // also drops a draft
  export interface StripTab { key: string; id: string | null; label: string; title?: string; kind: 'general' | 'item' | 'draft'; active: boolean; closable: boolean; marker: 'approval' | 'busy' | 'unread' | null }
  export function stripModel(tabs: AssistantTab[], s: TabState, unread: ReadonlySet<string>, generalLabel: string): StripTab[]
  export function finishedTurns(prev: AssistantTab[], next: AssistantTab[]): string[] // ids whose turn_in_flight went true → false
  ```
  Semantics: `onRouteChange` with an item matching an open tab → that tab active, draft cleared; with an item not in tabs → `lookup: item`, state unchanged; with no item → state unchanged except a draft is removed and `activeId = beforeDraft`. `onLookup` returns `s` unchanged when `current` (the route's item now) is not `requested` (compare `itemKey`); found → active; null → `draft = item`, `beforeDraft = activeId`, `activeId` unchanged (the panel shows the draft because `draft != null`). `onClose(activeId)` → `activeId = null`. Marker priority: approval > busy > unread; General never closable; the draft renders last with `kind: 'draft'`, `label: "+" + display key`.

- [ ] **Step 1: Write the failing Vitest suite** `assistantTabs.test.ts` with these cases (names verbatim):
  `visiting an item with an open tab activates it` · `visiting an item without a tab asks for a lookup and keeps the active tab` · `a lookup that finds a chat activates it` · `a lookup that finds nothing shows a draft and remembers the previous tab` · `leaving the item of a draft removes it and returns to the previous tab` · `navigating to a non-item page keeps the active item tab` · `a draft's first send swaps in the real tab` · `closing the active tab returns to General` · `closing the tab of the current item keeps it closed until the route changes` (`onClose(s, A)` → `activeId` null, `draft` null, and `stripModel(tabs without A, …)` has no A and General active; only a fresh `onRouteChange` for A, which the provider calls solely when the route's item key changes, asks for a lookup again) · `a stale lookup for an item no longer on screen is ignored` · `stripModel orders General, open items, then the draft` · `stripModel marks approval over busy over unread` · `General is never closable` · `finishedTurns reports tabs whose turn ended` · `routeItem reads an item page and ignores other pages`.
- [ ] **Step 2: Run** — `loom job run -d "assistant tabs vitest" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/assistantTabs.test.ts'` → FAIL (module missing).
- [ ] **Step 3: Implement** `assistantTabs.ts`, the new types and the four new API functions. Existing callers are untouched, so the build stays green.
- [ ] **Step 4: Run** the suite → PASS; `… 'cd web && npm run typecheck'` → no errors.
- [ ] **Step 5: Commit** the listed files (plus any call-site edits Step 3 needed): `[ADEVT-92] Add assistant tab state and conversation API client`.

---

### Task 6: Provider, tab strip and panel

**Files:**
- Modify: `web/src/contexts/assistantPanelContext.ts`, `web/src/contexts/AssistantContext.tsx`, `web/src/hooks/useAssistantPanel.ts`
- Modify: `web/src/hooks/useAssistant.ts`, `web/src/api/assistant.ts`
- Create: `web/src/components/assistant/AssistantTabs.tsx`
- Modify: `web/src/components/assistant/AssistantPanel.tsx`, `web/src/components/assistant/ContextChip.tsx`
- Modify: `web/src/i18n/{en,ar,de,es,fr,ja,ko,pt,zh}.json`

**Interfaces:**
- Consumes: Task 5 API functions and helpers.
- Produces (context value additions): `tabs: AssistantTab[]`, `tabState: TabState`, `selectTab(id: string | null): void`, `closeTab(id: string): Promise<void>`, `adoptDraft(tab: AssistantTab): void`, `unread: ReadonlySet<string>`, `generalId: string | null` (the General tab's id from the list).
- API (`web/src/api/assistant.ts`): the existing five gain a leading `conversationId: string` and use `/assistant/conversations/${id}…`: `getAssistantConversation(id, before?)`, `sendAssistantMessage(id, text, context)`, `answerAssistantApproval(id, approvalId, allow, forChat)`, `newAssistantChat(id)`, `streamAssistantEvents(id, after, onEvent, signal)` (the legacy `/assistant/conversation` routes stay on the server for other clients; the web app stops using them).
- Hook: `useAssistantConversation(open: boolean, conversationId: string | null)` — `null` (a draft) yields an empty `TranscriptState` and no load or stream; a change of id aborts the old loop and loads the new one. `useAssistantTabs(enabled: boolean)` — React Query `['assistant', 'tabs']`, `refetchInterval` 5000 while any tab has `turn_in_flight || awaiting_approval`, else off. Mutations take the conversation id.

Behaviour:
- `AssistantProvider` (inside the router, so `useLocation` works) runs only when `available`. An effect keyed on `itemKey(routeItem(pc))` (not on `tabs`; read tabs through a ref) applies `onRouteChange`, and on `lookup` calls `openItemConversation`, then `onLookup(state, requested, currentRouteItemFromRef, found)`, then invalidates `['assistant','tabs']`. This runs whether the panel is open or not; it never changes `open`.
- On each tabs refetch: ids from `finishedTurns(prev, next)` that are not active go into `unread` (cleared on select), and any non-empty result invalidates non-assistant queries (`predicate: q => q.queryKey[0] !== 'assistant'`), as the stream's tool events already do.
- `AssistantPanel`: the conversation shown is `tabState.draft ? null : (tabState.activeId ?? generalId)`. Send: in a draft, `createItemConversation(draft)` → `sendAssistantMessage(tab.id, text, null)` → `adoptDraft(tab)` (activate after the send resolves, so the load sees the stored message); in an item tab, send with `context: null`; in General, today's page context. "New chat" acts on the shown conversation (disabled for a draft).
- Closing: an idle tab closes at once; a tab with `turn_in_flight` or `awaiting_approval` opens a `<Modal>` titled `assistant.closeBusyTitle` with body `assistant.closeBusyConfirm` and buttons `common.cancel` / `assistant.closeAndStop`. Then `closeAssistantConversation(id)`, `onClose`, invalidate tabs.
- `AssistantTabs.tsx` renders `stripModel(...)`: a horizontally scrolling `role="tablist"` (`overflow-x-auto`, no wrapping), each tab a `role="tab"` button with `aria-selected`, `data-testid="assistant-tab"` and `data-tab-key={key}`; the draft italic and muted with `+`; × (`aria-label={t('assistant.tabs.close')}`) on closable tabs, shown on hover and on the active tab; marker: amber dot (`assistant.tabs.awaitingApproval` as sr-only text), indigo pulsing dot (`assistant.tabs.working`), indigo dot (`assistant.tabs.unread`). Item title tooltip per `web/CLAUDE.md`'s group/hover pattern, never `title=`.
- `ContextChip` gains `pinned?: boolean`: pinned shows a `Pin` icon, no ×, `aria-label`/text from `assistant.context.pinned` ("Chat about {{item}}"); the panel passes `pinned` and the item's display id for item and draft tabs.
- Strings (en, then all locales): `assistant.tabs.general` "General", `assistant.tabs.close` "Close tab", `assistant.tabs.awaitingApproval` "Waiting for your approval", `assistant.tabs.working` "Replying", `assistant.tabs.unread` "New reply", `assistant.tabs.label` "Assistant chats", `assistant.context.pinned` "Chat about {{item}}", `assistant.closeBusyTitle` "Stop and close?", `assistant.closeBusyConfirm` "The assistant is still working in this chat. Closing it stops the reply; the history is kept.", `assistant.closeAndStop` "Stop and close".

- [ ] **Step 1: Implement** the provider, hooks, tab strip, chip and panel changes as above (this task's tests are Task 7's E2E plus the lint/typecheck/unit gates; the pure logic was tested in Task 5).
- [ ] **Step 2: Run** `loom job run -d "web checks" -- nix develop -c sh -c 'cd web && npm run lint && npm run typecheck && npx vitest run'` → all pass (i18n completeness included).
- [ ] **Step 3: Commit** the listed files: `[ADEVT-92] Show assistant chats as tabs, one per work item`.

---

### Task 7: E2E coverage

**Files:**
- Modify: `test/e2e/tests/admin/assistant.spec.ts`
- Modify: `test/e2e/lib/assistant.ts` (helpers only, if needed)

**Interfaces:**
- Consumes: the stub's `conversation_id` turns (Task 2), tab test ids from Task 6 (`assistant-tab`, `data-tab-key`, `assistant-context`).

- [ ] **Step 1: Fix the existing specs** for the new default: on an item page the item's tab is active. `chat on a work item…`: the turn now goes to the item chat — keep its assertions (the item key is in the preamble, `namespace` is `default`), add `expect(turns[0].system_prompt).toContain(\`This conversation is about work item ${key}-${item.item_number}\`)`. `resetAssistant`: also close the spec admin's item conversations (`GET /api/v1/assistant/conversations`, then `POST …/{id}/close` for each `kind === 'item'`). Any other spec that navigates to an item page and expects General's transcript should navigate elsewhere or select General.
- [ ] **Step 2: Add specs** (names verbatim; stub runner, the spec admin, a fresh project per test as the file does):
  - `visiting an item opens a draft tab that disappears if nothing is sent` — goto item A, the active tab has key `+…A`; goto the project's items list → no tab for A.
  - `an item chat keeps its own history and context while the user works elsewhere` — goto item A, send "first"; goto the board; the active tab is still A; send "second"; the stub's last turn has A's key in its preamble and not `board`; select General, send "general" → its preamble names the board page.
  - `closing an item tab keeps its history for the next visit` — chat on A, close its tab (×) while still on A's page; select General and send a message (the tab list refetches) → still no tab for A; goto another page, goto A → tab A active with "first" in the transcript.
  - `two item chats are separate conversations` — chat on A, then on B; the stub's turns for A and B carry different `conversation_id`s and neither equals the admin's user id; General's id is the admin's id.
  - `closing a busy chat asks first` — on item A send "close this" (the stub asks for an approval and holds the turn); the tab shows the awaiting-approval marker; click ×, `getByRole('dialog')` with heading "Stop and close?" (per `test/e2e/CLAUDE.md`), confirm → the tab is gone; revisit A → the approval card shows its final outcome, not Approve/Deny buttons.
- [ ] **Step 3: Run the spec** in Docker: `loom job submit -d "e2e assistant" -- make test-e2e` (the dev server is for targeted runs only; see `docs/claude/e2e-dev-server.md` if you run just this spec against it) → all assistant specs pass, no other spec regresses.
- [ ] **Step 4: Commit** the listed files: `[ADEVT-92] Cover item-bound assistant chats end to end`.

---

### Task 8: Architecture docs

**Files:**
- Modify: `docs/ARCHITECTURE.md` ("AI assistant" section)

- [ ] **Step 1: Update** the section: conversations are one General chat per user (its id is the user's id) plus one per work item per user, private to that user; the runner keeps one `claude` process per conversation (work dir `WorkRoot/<conversation id>`); the API caps a user at 4 live chats and stops the least recently active idle one; closing a tab stops its process; item chats get the bound item's preamble and a system-prompt line, never the page context; link `docs/superpowers/specs/2026-12-03-item-bound-assistant-chats-design.md`. Fix "keeps one `claude -p` process per user" and "a background consumer per live user".
- [ ] **Step 2: Run** `loom job run -d "lint docs" -- nix develop -c make lint-docs` → PASS.
- [ ] **Step 3: Commit**: `[ADEVT-92] Document item-bound assistant chats`.
