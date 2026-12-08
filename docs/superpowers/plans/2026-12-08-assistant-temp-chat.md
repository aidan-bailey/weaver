# Assistant Temp Chat Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A "Temp chat" button in the assistant panel opens a throwaway chat in a modal that runs on its own model settings (`sonnet`/`high` by default), gets no page context, and is deleted when the modal closes.

**Architecture:** A temp chat is an `assistant_conversations` row with `temporary = true`, so the runner, consumer, transcript, stream and approvals work unchanged. A new route creates one; the existing close route deletes it; the worker's sweep deletes ones a closed browser left behind. The web modal reuses the panel's message list, input and conversation hook.

**Tech Stack:** Go (chi, database/sql + lib/pq, zerolog), Postgres migrations, React + TanStack Query + i18next, Playwright.

**Spec:** `docs/superpowers/specs/2026-12-08-assistant-temp-chat-design.md`

## Global Constraints

- Commit messages start with `[ADEVT-401]`; never add a `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it).
- Stage by path (`git add <paths>`), never `git add -A`/`.`/`commit -a`.
- mise is not installed here: run Go and npm through `nix develop -c …`, and run every build, test or lint through `loom job run -d "<what>" -- …` in the foreground (never backgrounded).
- Setting keys: `assistant_temp_model`, `assistant_temp_effort`. Defaults when unset or invalid: model `sonnet`, effort `high`.
- Error keys: `assistant_temp_model_invalid`, `assistant_temp_effort_invalid`; reuse `assistant_conversation_not_found` for a deleted temp chat.
- Tab kind for a temp conversation: `"temp"`. Route: `POST /api/v1/assistant/conversations/temp` → `201` with `{ "data": AssistantTabView }`.
- Sweep idle threshold: 1 hour (`last_active_at` older than `now - 1h`, process not live).
- Every UI string goes in `web/src/i18n/en.json` and, translated, in `ar de es fr ja ko pt zh` (`web/src/i18n/i18n.test.ts` fails on missing or untranslated values). Error keys go in as `errors.<key>`.
- Never open a `<Modal>` over another; the temp chat's approvals render inline as in the panel.
- Times stay UTC on the server.

## Review Focus

1. **Opening or creating an item chat after the migration.** The uniqueness rule becomes a partial unique index, and Postgres only infers a partial index for `ON CONFLICT` when the statement repeats its predicate; without `WHERE NOT temporary` every item-chat create fails with "no unique or exclusion constraint matching". Pinned by the shape test in Task 1 and by the existing item-chat E2E tests run in Task 7.
2. **Escape while the skill picker is open inside the temp modal** must close only the picker, not the modal (which would end the chat). Fixed in Task 5 (`stopPropagation`), pinned by an E2E test in Task 7.
3. **A temp chat deleted behind the modal's back** (swept, or closed from another tab): the modal says it ended and the next message starts a fresh chat instead of failing forever. Task 5 behavior, Task 7 E2E test.
4. **Another admin's temp conversation ID** must answer 404 on every route, never act on it. Handler test in Task 3.
5. **A stored temp setting that no longer validates** falls back to `sonnet`/`high` for that field alone, and never to the runner's or the main chat's model. Service test in Task 2.

---

### Task 1: Schema, model and repository

**Files:**
- Create: `api/internal/database/migrations/000083_assistant_temp_conversations.up.sql`, `…down.sql`
- Modify: `api/internal/model/assistant.go` (`AssistantConversation`)
- Modify: `api/internal/repository/assistant.go`
- Test: `api/internal/repository/assistant_test.go`

**Interfaces:**
- Produces: `model.AssistantConversation.Temporary bool`;
  `(*AssistantRepository).CreateTemp(ctx context.Context, userID uuid.UUID) (*model.AssistantConversation, error)`;
  `(*AssistantRepository).DeleteTemp(ctx context.Context, id uuid.UUID) error`;
  `(*AssistantRepository).DeleteStaleTemp(ctx context.Context, idleBefore time.Time, keep []uuid.UUID) ([]model.AssistantConversation, error)`.

- [ ] **Step 1: Write the failing shape tests** in `api/internal/repository/assistant_test.go` (the file's style: `strings.Contains` on the query consts):
  - `TestEnsureItemConversationQuery_Shape`: change its wanted string to `"ON CONFLICT (user_id, work_item_id) WHERE NOT temporary"` (keep `"closed_at = NULL"`).
  - `TestCreateTempConversationQuery_Shape`: `createTempConversationQuery` contains `"temporary"`, `"VALUES ($1, $2, NULL, true)"`, `"RETURNING "`.
  - `TestDeleteTempQuery_Shape`: `deleteTempQuery` contains `"id = $1"` and `"AND temporary"` (a General or item row can never be deleted through it).
  - `TestDeleteStaleTempQuery_Shape`: `deleteStaleTempQuery` contains `"temporary"`, `"last_active_at < $1"`, `"id <> ALL($2::uuid[])"`, `"RETURNING "`.
  - `TestAssistantConversationColumns_Temporary`: both `assistantConversationColumns` and `qualifiedAssistantConversationColumns` end with `temporary` / `c.temporary`.

- [ ] **Step 2: Run them and see them fail**
  Run: `loom job run -d "repo shape tests" -- nix develop -c sh -c 'cd api && go test ./internal/repository/ -run "Query_Shape|Columns_Temporary" -race'`
  Expected: FAIL (undefined consts; ensure query lacks the predicate).

- [ ] **Step 3: Write the migration.** Up:
  ```sql
  ALTER TABLE assistant_conversations ADD COLUMN temporary BOOLEAN NOT NULL DEFAULT false;
  ALTER TABLE assistant_conversations DROP CONSTRAINT uq_assistant_conversations_user_item;
  -- One General (work_item_id NULL) and one row per item per user, as before;
  -- temp rows (also work_item_id NULL) are exempt. ON CONFLICT must repeat the
  -- predicate (WHERE NOT temporary) to infer this index.
  CREATE UNIQUE INDEX uq_assistant_conversations_user_item
      ON assistant_conversations (user_id, work_item_id) NULLS NOT DISTINCT WHERE NOT temporary;
  COMMENT ON COLUMN assistant_conversations.temporary IS 'a temp chat: never listed, deleted when closed';
  ```
  Down: `DELETE FROM assistant_conversations WHERE temporary;`, drop the index, re-add the constraint exactly as `000072` declares it, drop the column.

- [ ] **Step 4: Implement the model field and repository changes**
  - `Temporary bool` on `model.AssistantConversation`; append `temporary` to both column consts and scan it last in `scanAssistantConversation`.
  - `ensureItemConversationQuery`: `ON CONFLICT (user_id, work_item_id) WHERE NOT temporary DO UPDATE …` (rest unchanged).
  - `createTempConversationQuery`: `INSERT INTO assistant_conversations (id, user_id, work_item_id, temporary) VALUES ($1, $2, NULL, true) RETURNING ` + columns; `CreateTemp` uses `uuid.New()` (v4, like `EnsureItemConversation`).
  - `deleteTempQuery`: `DELETE FROM assistant_conversations WHERE id = $1 AND temporary`; messages go with it through `fk_assistant_messages_conversation … ON DELETE CASCADE`.
  - `deleteStaleTempQuery`: `DELETE FROM assistant_conversations WHERE temporary AND last_active_at < $1 AND id <> ALL($2::uuid[]) RETURNING ` + columns. `DeleteStaleTemp` passes `idleBefore.UTC()` and `pq.Array` of the `keep` IDs as strings (an empty, non-nil slice when `keep` is empty). One statement, so the staleness check and the delete can't be split by a concurrent Send's `Touch`.
  - Doc comments on each method say what it is for (Close, Sweep).

- [ ] **Step 5: Run the tests and see them pass** (same command as Step 2). Expected: PASS.

- [ ] **Step 6: Commit**
  ```bash
  git add api/internal/database/migrations/000083_assistant_temp_conversations.up.sql api/internal/database/migrations/000083_assistant_temp_conversations.down.sql api/internal/model/assistant.go api/internal/repository/assistant.go api/internal/repository/assistant_test.go
  git commit -m "[ADEVT-401] Temp assistant conversations: schema and repository"
  ```

---

### Task 2: Temp chat model settings

**Files:**
- Modify: `api/internal/model/system_setting.go`, `api/internal/service/assistant.go`
- Modify: `web/src/i18n/{en,ar,de,es,fr,ja,ko,pt,zh}.json` (two error keys)
- Test: `api/internal/service/assistant_test.go`, `api/internal/handler/system_setting_test.go`

**Interfaces:**
- Produces: `model.SettingAssistantTempModel = "assistant_temp_model"`, `model.SettingAssistantTempEffort = "assistant_temp_effort"`;
  consts `assistantTempDefaultModel = "sonnet"`, `assistantTempDefaultEffort = "high"` in `service`;
  `(s *AssistantService) tempModelSettings(ctx context.Context) (modelName, effort string)` — never empty;
  `AssistantStatusView.TempModelSetting` (`json:"temp_model_setting,omitempty"`), `.TempEffortSetting` (`json:"temp_effort_setting,omitempty"`) — the raw admin settings, empty when unset.

- [ ] **Step 1: Write the failing tests**
  - `api/internal/handler/system_setting_test.go`, the table at the `assistant_effort` rows: add
    `{"assistant_temp_effort", `{"value":"high"}`, 200, ""}`, `{"assistant_temp_effort", `{"value":"turbo"}`, 400, "assistant_temp_effort_invalid"}`, `{"assistant_temp_model", `{"value":"haiku"}`, 200, ""}`, `{"assistant_temp_model", `{"value":"-rm"}`, 400, "assistant_temp_model_invalid"}`.
  - `TestAssistant_StatusReportsTempModelSettings`: with `assistant_temp_model = "haiku"`, `assistant_temp_effort = "max"` → `st.TempModelSetting == "haiku" && st.TempEffortSetting == "max"`; with neither set → both `""`.
  - `TestAssistant_TempModelSettings` (table, like `TestAssistant_SendDropsInvalidModelSettings`): unset → `"sonnet","high"`; set `"haiku"`/`"max"` → those; bad effort `"turbo"` with model `"haiku"` → `"haiku","high"`; bad model `"-x"` with effort `"low"` → `"sonnet","low"`; read error on the model key → `"sonnet"` plus the stored effort; main settings `assistant_model = "opus"`, `assistant_effort = "low"` with temp unset → still `"sonnet","high"`.

- [ ] **Step 2: Run them and see them fail**
  Run: `loom job run -d "temp settings tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ ./internal/handler/ -run "TempModelSettings|TestSystemSettingSetHandler_AssistantModelSettings" -race'`
  Expected: FAIL (undefined names; the temp keys saved unchecked).

- [ ] **Step 3: Implement**
  - The two constants in `model/system_setting.go`, documented beside `SettingAssistantModel`.
  - `errAssistantTempModelInvalid`, `errAssistantTempEffortInvalid` (keyed as in Global Constraints; English messages name the setting; the effort one carries the `allowed` param like `errAssistantEffortInvalid`).
  - `assistantModelSetting` gains the two temp keys with the same validators. `SystemSettingService` already calls it for every key, so saving is checked with no other change.
  - `tempModelSettings`: `modelSetting(ctx, key)` per field, falling back to the default constant when it returns `""`.
  - `Status` fills the two new view fields beside `ModelSetting`/`EffortSetting`.
  - `errors.assistant_temp_model_invalid` and `errors.assistant_temp_effort_invalid` in all nine locale files, translated, next to `errors.assistant_model_invalid`.

- [ ] **Step 4: Run the tests and see them pass** (Step 2's command, plus `nix develop -c sh -c 'cd web && npm ci && npx vitest run src/i18n'` as a second job). Expected: PASS.

- [ ] **Step 5: Commit**
  ```bash
  git add api/internal/model/system_setting.go api/internal/service/assistant.go api/internal/service/assistant_test.go api/internal/handler/system_setting_test.go web/src/i18n/*.json
  git commit -m "[ADEVT-401] assistant_temp_model and assistant_temp_effort settings"
  ```

---

### Task 3: Create, send to and close a temp chat (service and handler)

**Files:**
- Modify: `api/internal/service/assistant.go`, `api/internal/service/assistant_hub.go`, `api/internal/handler/assistant.go`
- Test: `api/internal/service/assistant_test.go` (`asvRepo` fake), `api/internal/handler/assistant_test.go` (`ahtRepo` fake)

**Interfaces:**
- Consumes: Task 1's `CreateTemp`, `DeleteTemp`, `Temporary`; Task 2's `tempModelSettings`.
- Produces: `AssistantRepo` gains `CreateTemp(ctx, userID uuid.UUID) (*model.AssistantConversation, error)` and `DeleteTemp(ctx, id uuid.UUID) error`;
  `assistantKindTemp = "temp"`;
  `(s *AssistantService) CreateTempConversation(ctx context.Context, info *model.AuthInfo) (*AssistantTabView, error)`;
  `(h *assistantHub) forget(c uuid.UUID)`; `(s *AssistantService) forget(conv uuid.UUID)`;
  `(h *AssistantHandler) CreateTemp(w, r)` on `POST /conversations/temp`.

- [ ] **Step 1: Update both repo fakes.** `asvRepo` and `ahtRepo` get `CreateTemp` (a row with `Temporary: true`, `WorkItemID: nil`, fresh `uuid.New()`) and `DeleteTemp` (deletes the row only if `Temporary`, plus its messages). Their `GetItemRef` already answers `ErrNotFound` for a nil `WorkItemID`.

- [ ] **Step 2: Write the failing service tests** (`assistant_test.go`, helpers `newAsvEnv`, `e.runner.turnsCopy()`, `e.finishTurn`, `eventually`):
  - `TestAssistantTemp_CreateIsNotATab`: the returned tab has `Kind == "temp"`; `e.repo.conv(tab.ID).Temporary`; `ListConversations` returns only General.
  - `TestAssistantTemp_SendUsesTempSettingsAndNoContext`: main settings `opus`/`low`, temp unset; `Send(ctx, e.admin, tab.ID, "q", &model.AssistantPageContext{Namespace: "default", ProjectKey: "ADEVT", Page: "item", ItemNumber: 3})` → the turn has `Model == "sonnet"`, `Effort == "high"`, `Text == "q"`, `Namespace == ""`, and its `SystemPrompt` equals the one a General turn gets.
  - `TestAssistantTemp_SkillHasNoPageContext`: with the recording skills fake used by `TestSend_SkillContext_NoPageContext`, `Send(temp, "/x hi", pc with a namespace and project)` looks the skill up with namespace `""` and project `""`.
  - `TestAssistantTemp_CloseDeletesAndForgets`: send, open a `Subscribe`, then `CloseConversation` → runner stopped once for the temp ID; the minted key revoked; `e.repo.conv(tab.ID)` gone and no message left for it; the subscriber channel closed; and `e.svc.states`, `e.svc.convLocks`, `e.svc.views`, `e.svc.hub.convs` hold no entry for the ID; `Conversation(ctx, e.admin, tab.ID, nil, 50)` → `errAssistantConversationNotFound`.
  - `TestAssistantTemp_MainChatUntouched`: General gets a message and a finished turn (`ClaudeSessionID` set); a temp chat sends, finishes and closes; General's messages and row (`ClaudeSessionID`, `LastSeq`) are unchanged.
  - `TestAssistantTemp_OtherUserNotFound`: a second admin's `Send`, `Conversation`, `Subscribe`, `Answer` and `CloseConversation` on the first admin's temp ID all return `errAssistantConversationNotFound`, and the row stays.

- [ ] **Step 3: Write the failing handler tests** (`assistant_test.go`, helpers `newAhtEnv`, `e.serve`, `errorKeyOf`, `e.tabs`, `ahtBase`):
  - `TestAssistantHandler_CreateTemp`: `POST ahtBase+"/conversations/temp"` → `201`, `data.kind == "temp"`; `e.tabs` lists only `general`.
  - `TestAssistantHandler_CloseTempDeletes`: create, `POST …/{id}/messages` `{"text":"hi"}` → 200; `POST …/{id}/close` → `204`; `GET …/{id}` → `404` with key `assistant_conversation_not_found`; `POST …/{id}/messages` → `404`, same key.
  - `TestAssistantHandler_TempOtherUser404`: another admin's `GET`, `POST messages` and `POST close` on the ID → `404` `assistant_conversation_not_found`.
  - `TestAssistantHandler_CreateTempAdminOnly`: a non-admin gets `403`; with the assistant off, an admin gets the same status and key as `TestAssistantHandler_Unavailable` asserts.

- [ ] **Step 4: Run them and see them fail**
  Run: `loom job run -d "temp chat service+handler tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ ./internal/handler/ -run "AssistantTemp|AssistantHandler_.*Temp" -race'`
  Expected: FAIL.

- [ ] **Step 5: Implement**
  - `AssistantRepo` interface: the two methods, documented.
  - `assistantConv` gains `temp bool`. In `resolve`, after the owner check and before `GetItemRef`, a `row.Temporary` row returns `{row, temp: true}` with no item.
  - `tabView` sets `Kind = assistantKindTemp` when `row != nil && row.Temporary`. Update the `Kind` comment on `AssistantTabView` to `"general" | "item" | "temp"`.
  - `CreateTempConversation`: `gate`, `repo.CreateTemp(ctx, info.UserID)`, return `tabView`.
  - `Send`: right after `resolve`, `if c.temp { pc = nil }` (so neither the skill lookup nor the preamble sees a page). Where it sets `req.Model, req.Effort`, use `s.tempModelSettings(ctx)` for a temp chat.
  - `CloseConversation`: for a temp chat, keep the stop, the key revoke and the view-locked `dropState`, skip `SetApprovalOutcome` (the rows are about to go), then `repo.DeleteTemp` and `s.forget(c.id)` instead of `SetClosed` and `hub.reset`. Update the doc comment.
  - `assistantHub.forget`: close every subscriber as `reset` does, then delete the hub's entry. `AssistantService.forget`: `hub.forget` and delete the conversation's entries in `states`, `convLocks` and `views` under `s.mu`. A caller still holding the old conv lock unlocks its own pointer, so deleting the map entry under it is safe.
  - Handler: `r.Post("/conversations/temp", h.CreateTemp)` in `Routes`, next to the item routes. `CreateTemp` calls the service and answers `writeData(w, http.StatusCreated, v)`, with errors through `handleAssistantError`.

- [ ] **Step 6: Run the tests and see them pass**, then the two packages whole:
  `loom job run -d "assistant service+handler" -- nix develop -c sh -c 'cd api && go test ./internal/service/ ./internal/handler/ -race -cover'`
  Expected: PASS, with coverage of both packages not lower than before.

- [ ] **Step 7: Commit**
  ```bash
  git add api/internal/service/assistant.go api/internal/service/assistant_hub.go api/internal/service/assistant_test.go api/internal/handler/assistant.go api/internal/handler/assistant_test.go
  git commit -m "[ADEVT-401] Create, send to and close a temp assistant chat"
  ```

---

### Task 4: The sweep deletes abandoned temp chats; architecture doc

**Files:**
- Modify: `api/internal/service/assistant.go` (`Sweep`), `docs/ARCHITECTURE.md` ("AI assistant")
- Test: `api/internal/service/assistant_test.go`, `api/internal/handler/assistant_test.go` (fake only)

**Interfaces:**
- Consumes: Task 1's `DeleteStaleTemp`.
- Produces: `AssistantRepo.DeleteStaleTemp(ctx, idleBefore time.Time, keep []uuid.UUID) ([]model.AssistantConversation, error)`; const `assistantTempIdle = time.Hour`.

- [ ] **Step 1: Add `DeleteStaleTemp` to both fakes.** It deletes and returns the temp rows with `LastActiveAt.Before(idleBefore)` whose ID is not in `keep`, with their messages.

- [ ] **Step 2: Write the failing test** `TestAssistant_SweepDeletesStaleTemp`: three temp rows for one user: `stale` (`LastActiveAt = e.now.Add(-2*time.Hour)`, `UpdatedAt` equally old, holding a key), `liveStale` (2 h idle, `e.runner.live` set) and `recent` (10 min idle). Plus a General row 2 h idle with no key. First, with `e.runner.liveErr` set, `Sweep` returns an error and all four rows remain. Then, with no error, `Sweep` → `stale` is gone and its key revoked; `liveStale`, `recent` and General remain.

- [ ] **Step 3: Run it and see it fail**
  Run: `loom job run -d "sweep temp test" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "Sweep" -race'`
  Expected: FAIL.

- [ ] **Step 4: Implement.** In `Sweep`, after the existing revoke loop, call `DeleteStaleTemp(ctx, s.now().Add(-assistantTempIdle), <IDs in live.Conversations>)` and `s.revoke` each returned row's `APIKeyID`. `ClearAPIKey` on a deleted row updates nothing, so that's harmless. A delete error is returned, wrapped. Extend the doc comment: the sweep runs in the worker process, so it has no in-memory state to drop. Note the accepted race too: a Send that resolved the row just before the delete fails with an error, and its key expires with its 24 h lifetime.

- [ ] **Step 5: Update `docs/ARCHITECTURE.md`**, "AI assistant". Add one bullet on temp chats. It covers the `temporary` rows (exempt from the one-General/one-per-item index), `POST /assistant/conversations/temp`, that close deletes the row, the sweep deleting temp rows idle over an hour with no live process, `assistant_temp_model`/`assistant_temp_effort` (default `sonnet`/`high`), and that a temp chat sends no page context and counts toward `assistantMaxChatsPerUser`. Also amend the model/effort bullet to say temp chats read their own pair.

- [ ] **Step 6: Run the test and the docs lint**
  `loom job run -d "sweep test" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -race'` and `loom job run -d "docs lint" -- nix develop -c make lint-docs`
  Expected: PASS both.

- [ ] **Step 7: Commit**
  ```bash
  git add api/internal/service/assistant.go api/internal/service/assistant_test.go api/internal/handler/assistant_test.go docs/ARCHITECTURE.md
  git commit -m "[ADEVT-401] Sweep deletes abandoned temp chats"
  ```

---

### Task 5: Temp chat button and modal (web)

**Files:**
- Create: `web/src/components/assistant/TempChatModal.tsx`
- Modify: `web/src/api/assistant.ts`, `web/src/api/assistantTypes.ts`, `web/src/hooks/useAssistant.ts`, `web/src/components/assistant/AssistantPanel.tsx`, `web/src/components/assistant/AssistantInput.tsx`, `web/src/i18n/*.json`

**Interfaces:**
- Consumes: `POST /assistant/conversations/temp` (201, `AssistantTab` with `kind: 'temp'`); the existing `/assistant/conversations/:id/{messages,stream,approvals,close}`.
- Produces: `createTempConversation(): Promise<AssistantTab>` (api);
  `AssistantTab['kind']` adds `'temp'`;
  `useCreateTempConversation()` (hook);
  `TempChatModal({ onClose }: { onClose: () => void }): ReactElement`;
  DOM contract for Task 7: a panel header button named **Temp chat**; inside the modal, a root `data-testid="assistant-temp-chat"`, a close button `aria-label` **Close temp chat**, the ended notice `data-testid="assistant-temp-ended"`, and the panel's own `assistant-input` / `assistant-user-message` test IDs (from the reused components).

- [ ] **Step 1: API, type and hook.** Add `createTempConversation` beside `createItemConversation`, `'temp'` to `AssistantTab.kind`, and `useCreateTempConversation` (a plain `useMutation`) beside `useCreateItemConversation`. Fix any exhaustive `kind` checks `npm run typecheck` reports.

- [ ] **Step 2: `AssistantInput`.** In the skill picker's Escape branch, also call `e.stopPropagation()`, with a comment: a `<Modal>` around the input closes on a document-level Escape.

- [ ] **Step 3: `TempChatModal`.** The panel renders it only while open (`{tempOpen && <TempChatModal …/>}`), so every open is a fresh instance with fresh state.
  - `<Modal open dismissable={false} onEscape={onClose}>` with no `title`. The header is drawn inside: an `h2` with `assistant.tempChat`, a hint line with `assistant.tempChatHint`, and a close button (lucide `X`, `aria-label` `assistant.tempChatClose`) that calls `onClose`. The layout has a fixed height (`min(80dvh, 40rem)`) with the message list scrolling inside and the input pinned at the bottom.
  - State: `conversationId: string | null` (null is a draft), `pendingText: string | null`, `ended: boolean`, and action and skill errors as in the panel. Data comes from `useAssistantConversation(true, conversationId)`, `useSendAssistantMessage`, `useAnswerAssistantApproval`, `useCreateTempConversation`, `useAssistantStatus(true)` (for `web_url`) and `useSkillsInEffect(undefined, undefined, true)`.
  - Sending follows `AssistantPanel`'s `doSend`. **First message (draft):** show `pendingText` over the empty transcript with `addOptimisticUser`, create the conversation, send with `context: null`, then adopt the ID. If the send failed after the create, still adopt it, as the panel adopts a draft. **Later messages:** `setState(addOptimisticUser)`, send, and `reload()` on error. Report errors exactly as `reportSendError` does.
  - **Ended:** when a send fails, or the hook's `error`, has key `assistant_conversation_not_found`, set `conversationId` to null and `ended` to true, and show `assistant.tempChatEnded` (`data-testid="assistant-temp-ended"`). The next successful first message clears `ended`.
  - Render `AssistantMessageList` and `AssistantInput` with the same props the panel passes, minus the prefill.
  - **Teardown:** keep `idRef` (the adopted ID) and `mountedRef`. The effect's setup sets `mountedRef.current = true`, because StrictMode runs setup twice. Its cleanup sets it false and, if `idRef.current` is set, calls `closeAssistantConversation(idRef.current)` and ignores errors (the sweep catches leftovers). If the create resolves after unmount, close that conversation at once and don't send.

- [ ] **Step 4: Panel button.** In `AssistantPanel`'s header, right after New chat, add a button with the same classes. It uses a lucide icon that exists in the pinned `lucide-react` (`MessageSquareDashed` if present) and `assistant.tempChat` as its text. It is disabled when `signedOut || unreachable`, and it sets `tempOpen`.

- [ ] **Step 5: Strings.** Add these to `en.json` and, translated, to the eight other locales: `assistant.tempChat` "Temp chat", `assistant.tempChatHint` "A throwaway chat on its own model, without the page. It's deleted when you close it.", `assistant.tempChatClose` "Close temp chat", `assistant.tempChatEnded` "This temp chat has ended. Your next message starts a new one."

- [ ] **Step 6: Lint, typecheck, unit tests**
  Run: `loom job run -d "web checks" -- nix develop -c sh -c 'cd web && npm ci && npm run lint && npm run typecheck && npx vitest run'`
  Expected: PASS.

- [ ] **Step 7: Commit**
  ```bash
  git add web/src/components/assistant/TempChatModal.tsx web/src/api/assistant.ts web/src/api/assistantTypes.ts web/src/hooks/useAssistant.ts web/src/components/assistant/AssistantPanel.tsx web/src/components/assistant/AssistantInput.tsx web/src/i18n/*.json
  git commit -m "[ADEVT-401] Temp chat button and modal in the assistant panel"
  ```

---

### Task 6: Temp chat row on the Features card (web)

**Files:**
- Modify: `web/src/utils/assistantModel.ts`, `web/src/api/assistantTypes.ts`, `web/src/components/assistant/AssistantCard.tsx`, `web/src/i18n/*.json`
- Test: `web/src/utils/assistantModel.test.ts`

**Interfaces:**
- Consumes: status fields `temp_model_setting`, `temp_effort_setting` (Task 2).
- Produces: `TEMP_CHAT_DEFAULT_MODEL = 'sonnet'`, `TEMP_CHAT_DEFAULT_EFFORT = 'high'`;
  `effectiveTempModelSettings(st: Pick<AssistantStatusView, 'temp_model_setting' | 'temp_effort_setting'>): { model: string; effort: string }`;
  DOM contract for Task 7: in `assistant-card`, `assistant-temp-effort` (select; first option "Default (high)"), `assistant-temp-model-input` (placeholder `sonnet`), a save button with `aria-label` **Save temp chat model**, and the line `assistant-temp-model` reading "Temp chat: {model} · effort {effort}".

- [ ] **Step 1: Write the failing unit tests** in `assistantModel.test.ts`, under `describe('effectiveTempModelSettings')`:
  `expect(effectiveTempModelSettings({})).toEqual({ model: 'sonnet', effort: 'high' })`;
  `expect(effectiveTempModelSettings({ temp_model_setting: 'haiku', temp_effort_setting: 'max' })).toEqual({ model: 'haiku', effort: 'max' })`;
  `expect(effectiveTempModelSettings({ temp_effort_setting: 'low' })).toEqual({ model: 'sonnet', effort: 'low' })`.

- [ ] **Step 2: Run and see it fail**
  Run: `loom job run -d "assistantModel test" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/assistantModel.test.ts'`
  Expected: FAIL.

- [ ] **Step 3: Implement**
  - The status type gains `temp_model_setting?` and `temp_effort_setting?`. Add the constants and `effectiveTempModelSettings`.
  - In `AssistantCard.tsx`, turn `AssistantModelSettings` into one component that a config parameterizes. The config holds the status fields, the setting keys, the test-ID prefix, the label keys, the default-effort label, the model placeholder and an optional save `aria-label`. Render it twice: the main pair, whose IDs, labels, testids and the Save button's name stay unchanged, and below it the temp pair. The temp pair has a small "Temp chat" subheading (`assistant.tempChat`), labels `assistant.tempEffortLabel`/`assistant.tempModelLabel`, Default label `effortDefaultLabel(TEMP_CHAT_DEFAULT_EFFORT)`, placeholder `TEMP_CHAT_DEFAULT_MODEL`, Save `aria-label` `assistant.tempModelSave`, and hint `assistant.tempModelSettingsHint`. Its `setQueryData` optimistic update writes the temp fields.
  - Next to `assistant-model` in the badge row, add `<span data-testid="assistant-temp-model">` with `t('assistant.tempModelLine', effectiveTempModelSettings(st))`.
  - Strings (en, translated in the eight others): `assistant.tempEffortLabel` "Temp chat effort", `assistant.tempModelLabel` "Temp chat model", `assistant.tempModelSave` "Save temp chat model", `assistant.tempModelLine` "Temp chat: {{model}} · effort {{effort}}", `assistant.tempModelSettingsHint` "Temp chats start with these. Default is sonnet at high effort, whatever the main chat uses."

- [ ] **Step 4: Web checks** (Task 5 Step 6's command). Expected: PASS.

- [ ] **Step 5: Commit**
  ```bash
  git add web/src/utils/assistantModel.ts web/src/utils/assistantModel.test.ts web/src/api/assistantTypes.ts web/src/components/assistant/AssistantCard.tsx web/src/i18n/*.json
  git commit -m "[ADEVT-401] Temp chat model and effort on the Features card"
  ```

---

### Task 7: E2E

**Files:**
- Modify: `test/e2e/tests/admin/assistant.spec.ts`

**Interfaces:**
- Consumes: Task 5's and Task 6's DOM contracts; `stubTurns`/`adminTurns`, `freshChat`, `openPanel`, `say`, `clearModelSettings`, `specAdmin` from the spec.

- [ ] **Step 1: Helpers.** Add `clearTempModelSettings(request)`, which deletes `assistant_temp_model` and `assistant_temp_effort` like `clearModelSettings`, and call it from `afterAll`. Add `openTempChat(page, panel)`, which clicks the panel's **Temp chat** button and returns `page.getByTestId('assistant-temp-chat')` once it is visible.

- [ ] **Step 2: Write the tests**
  - `'a temp chat runs on sonnet at high effort and leaves the main chat alone'`: set `assistant_model` `opus` and `assistant_effort` `low`, clear the temp settings, `seen = freshChat`, go to `/admin/integrations`. `say(panel, 'main question', 1)`, open the temp chat, `say(temp, 'temp question', 1)`. The turns since `seen` are two: `[0]` is `opus`/`low`; `[1]` is `sonnet`/`high` with `text === 'temp question'`, a `conversation_id` other than the admin's ID, and an empty `resume_session_id`. `GET /api/v1/assistant/conversations` lists only `general`. Close with **Close temp chat**: the temp root is hidden, and the panel still shows exactly one `assistant-user-message` ("main question") and one "Stub reply.". `GET /api/v1/assistant/conversations/<turns[1].conversation_id>` → 404. Reopen: no `assistant-user-message` in it. `say(temp, 'again', 1)` gives a turn with a new `conversation_id`. Finish with `clearModelSettings`.
  - `'the Features card sets the temp chat model and effort'`: on `/admin/features`, `assistant-temp-model` reads "Temp chat: sonnet · effort high" and the first `assistant-temp-effort` option reads "Default (high)". Select `max`, fill `haiku`, click **Save temp chat model**, and the line reads "Temp chat: haiku · effort max". `assistant-model` still reads "Model: opus · effort medium". Open the panel and the temp chat, `say` once, and the last turn is `haiku`/`max`. Reset with Default and an empty model plus Save, and the line reads "Temp chat: sonnet · effort high" after a reload.
  - `'Escape closes the skill picker but not the temp chat; the backdrop never closes it'`: open the temp chat and type `/` in its `assistant-input`. The `listbox` named "Skills" is visible; Escape hides it while the temp root stays visible. `page.mouse.click(5, 5)` leaves the temp root visible. Escape again hides it.
  - `'a temp chat deleted on the server says so, and the next message starts a new one'`: open the temp chat and `say(temp, 'one', 1)`. Take its ID from the last turn and `POST …/conversations/<id>/close` with the spec admin's token. `assistant-temp-ended` becomes visible. `say(temp, 'two', 1)` (the transcript is fresh, so one reply) gives a turn with a different `conversation_id`, and `assistant-temp-ended` is hidden.

- [ ] **Step 3: Run the spec in its own Docker stack** (`docs/claude/e2e-one-spec-docker.md`: build, `up -d --wait`, `--project=setup`, then `--project=admin --no-deps tests/admin/assistant.spec.ts`, then `down -v`), as one script through `loom job run -d "assistant e2e" --mem 4 -- sh -c '…'`, with a project name of `weaver-e2e-adevt401`.
  Expected: every test in `assistant.spec.ts` passes. That includes the existing item-chat tests, which exercise the partial index's `ON CONFLICT` (Review Focus 1).

- [ ] **Step 4: Commit**
  ```bash
  git add test/e2e/tests/admin/assistant.spec.ts
  git commit -m "[ADEVT-401] E2E: temp assistant chat"
  ```

- [ ] **Step 5: Full gates.** `loom job run -d "make test" -- nix develop -c make test`, then `loom job run -d "full e2e" --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e`.
  Expected: both PASS.
