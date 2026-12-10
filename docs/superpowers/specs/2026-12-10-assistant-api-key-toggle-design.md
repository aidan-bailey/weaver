---
status: approved
item: ADEVT-561
---

# AI assistant: switch between the subscription and an API key

## Intent

The admin wants to run the AI assistant on either their Claude subscription (the login in the
`assistant` container) or an Anthropic API key, with both set up at once, and flip between them
from Weaver without restarting anything.

## Goals

- A Subscription / API key switch on the AI assistant card (System Settings → Features).
- Both credentials can be configured at the same time; the switch decides which one chats use.
- The card shows the state of each: subscription signed in or not, key set or not.

## Non-goals

- Opening the assistant to non-admins, which the original design pairs with API-key mode
  (`2026-12-02-ai-assistant-design.md` §7).
- Entering the key in the browser or storing it in Weaver.
- Checking that the key is valid before it is used.
- A per-user or per-chat choice: one switch for the instance.

## Anti-goals

- A chat billed to the credential the admin didn't pick: no silent fallback either way.
- The key in Weaver's database, an API response, a log line or the runner's status output.

## Approaches

| | Approach | Trade-off |
|---|---|---|
| **Chosen** | **Key on the `assistant` container only, switch in Weaver.** The key is set once in `.env` and reaches only the assistant container; the switch is a system setting the API sends with each chat start, like the model and effort settings. | Changing the key itself means editing `.env` and restarting the container. The api and worker load all of `.env`, so they hold the key unused (as they do Graphiti's `LLM_API_KEY`). Weaver's database never sees it. |
| Rejected | Key typed into the card, encrypted in Weaver (like the SMTP password), sent to the runner with each chat start. | No restarts, but Weaver holds an Anthropic credential and sends it on every start, and it needs a write-only secret field, API changes and strings in every locale. |
| Dropped | `ANTHROPIC_API_KEY` set directly on the container. | Every `claude` process, and the sign-in check, would always use the key (in `-p` mode it beats the login), so there is nothing to switch. |

## Design

- **The key.** `.env` gains `ASSISTANT_ANTHROPIC_API_KEY`; `docker-compose.yml` passes it to the
  `assistant` service only. The runner reads it at startup. No child process sees it under that
  name, and only a `claude` process started in key mode sees it, as `ANTHROPIC_API_KEY`. The runner
  also drops any `ANTHROPIC_API_KEY` it inherited, so the switch alone decides.
- **The switch.** A system setting `assistant_auth`: `"subscription"` (the default, and what unset
  means) or `"api_key"`. `SystemSettingService` rejects any other value with the keyed error
  `assistant_auth_invalid`, where it checks the model settings today.
- **Each chat start.** The API reads the setting and sends it as a new `auth` field on
  `assistant.TurnRequest`. When the runner starts a `claude` process it builds the environment
  from the switch: subscription strips `ANTHROPIC_API_KEY`; key mode adds it. Key mode with no key
  set is refused (HTTP 409 `api_key_missing` → `assistant.ErrAPIKeyMissing` → keyed error
  `assistant_api_key_missing`, shown in the panel). An empty `auth` means subscription. The API and
  runner ship in the same release, so an old runner ignoring the field is not handled.
- **Flipping the switch.** A change to `assistant_auth` stops every running conversation, as
  switching the assistant off already does (the `SetOnChange` hook in `api/cmd/server/main.go`
  calling `StopAll`), so no process keeps using the old credential. Each chat resumes its
  conversation on its next message under the new one; a reply in progress when the switch flips is
  cut off.
- **Status.** The runner's `/v1/status` adds `api_key_set`; `signed_in` keeps meaning the
  subscription and is probed with `ANTHROPIC_API_KEY` stripped (with a key set, `claude auth status`
  reports `loggedIn: true` for any key, valid or not). `AssistantStatusView` adds `api_key_set` and
  `auth_setting`. The E2E stub (`test/e2e/stubs/assistant/server.mjs`) reports `api_key_set` too.
- **The card.** The switch sits with the model settings. The API key option is disabled while no key
  is set, with a hint naming `ASSISTANT_ANTHROPIC_API_KEY`. The status line follows the selected
  mode: subscription shows Signed in / Signed out and the sign-in command; key mode shows Key set,
  noting that a wrong key shows up on the first message. If key mode is selected and the key
  disappears, the card warns that chats will be refused.
- **Docs.** `MANUAL_INSTALL.md` §10, the `.env.template` assistant block, the compose comment above
  the `assistant` service and `docs/ARCHITECTURE.md`'s AI assistant section, which today say
  Weaver never holds a credential and that no Claude credential goes in `.env`: true for the
  subscription login, no longer the whole story.

## Constraints

- Repo rules: a new string in every locale; error keys in snake_case; a handler test for the
  setting's validation; an E2E test for the card's switch; 80% package coverage.
- Production on fresco runs a vendored compose file, which needs the new variable copied in by hand.

## Left to the builder

- The card's layout and wording.
- Where the runner's environment filtering lives, and how it is unit tested.
- Whether the flip reuses the `SetOnChange` hook's `StopAll` path as is or through a service method.

## To check by hand

- Resuming a conversation started on the subscription under the key, and back. Claude Code keeps
  sessions on disk, so `--resume` should work across credentials; if the API rejects the earlier
  turns, the chat errors and New chat is the way out. This needs a real key: the E2E stub can't
  show it.
