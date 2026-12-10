# Item checks, plan 1: the model provider setting and the Go model client Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let an admin save a model API key in Weaver, encrypted, from a card on System Settings → Integrations, and give the Go code a client that makes one structured-output call with it.

**Architecture:** A new system setting, `model_provider`, holds the provider, model, optional base URL and the API key encrypted with the existing `crypto.Encryptor`, as the SMTP password is. Only its own admin routes read and write it: the generic settings routes mask the key on read and refuse to write or delete it. A new package, `api/internal/modelprovider`, loads and decrypts the setting and wraps the Anthropic Go SDK in one call that returns schema-shaped JSON and a typed error. Nothing calls the client yet; plan 2 (the check) is its first caller.

**Tech Stack:** Go (`api/`), `github.com/anthropics/anthropic-sdk-go/v2` v2.20.0, React + TanStack Query (`web/`), Playwright (`test/e2e/`).

**Spec:** `docs/superpowers/specs/2026-12-10-item-checks-design.md` (§7.3 "Client" and "Failures", §7.6 "Model provider" and "Only the setting's own routes read and write it"). This is the first of three plans: plan 2 builds the check, its storage, its API and the feature switch; plan 3 builds the surfaces, the rest of the E2E and the user docs.

## Global Constraints

- Setting key `model_provider`, a JSON object: `{"provider","model","base_url","api_key"}`. `provider` is `anthropic` and nothing else. `model` defaults to `claude-haiku-5-5`. `base_url` is optional. `api_key` is stored as `crypto.Encryptor` ciphertext, never in clear.
- The key's plaintext and its ciphertext never appear in an API response, a log line or an error message. A read returns `model.PasswordMask` (`••••••••`) in the key's place; a write that sends the mask or an empty key keeps the stored key.
- Admins only (`requireAdmin` in the service, the `/admin` route group's `middleware.RequireAdmin`).
- Error keys, never renamed once released: `model_provider_provider_invalid`, `model_provider_model_invalid`, `model_provider_base_url_invalid`, `model_provider_key_invalid`, `model_provider_key_required`, `model_provider_generic_write`.
- Every new UI string and error key goes in all nine `web/src/i18n/*.json` files (`ar de en es fr ja ko pt zh`), as flat dotted keys (`"errors.model_provider_key_required"`), translated, not left in English.
- No migration: `system_settings` is free-form key/JSONB.
- The Go client is built with `option.WithoutEnvironmentDefaults()`: `ANTHROPIC_API_KEY`, `ANTHROPIC_BASE_URL` and the SDK's other environment variables never change which key or host a call uses.
- Adding the SDK must not change the `go` directive in `api/go.mod` (`go 1.25.5`; the SDK needs `go 1.25`). If `go get` or `go mod tidy` rewrites that line or adds a `toolchain` line, stop and report: a toolchain change has its own rule (`mise.toml`, `scripts/check-toolchain.sh`).
- Layering as `api/CLAUDE.md` has it: handler → service → repository; an interface is declared by the package that consumes it; every returned error is wrapped with context; `log.Ctx(ctx)` only.
- Commit messages start `[ADEVT-597]` and carry no `Co-Authored-By` trailer (the commit hook rejects one). Stage by path; never `git add -A`, `git add .` or `git commit -a`.
- mise is not installed on this machine: run Go, Node and make through `nix develop -c`, and run every build, test, typecheck or lint through `loom job run -d "<what>" --mem 3 -- <cmd>` in the foreground (E2E: `--lock weaver-e2e --mem 4`).

## Review Focus

1. **The form sends the mask or nothing when no key is stored** (a first save without typing a key, or a script replaying a read): the save is refused with `model_provider_key_required`; the mask is never encrypted and stored as a key. Pinned by `TestModelProvider_PutWithoutKeyWhenNoneStored` (Task 2).
2. **`JWT_SECRET` changed after the key was saved**, so the ciphertext no longer decrypts: the read says so (`key_unreadable: true`, no mask) instead of showing a saved key, a save that keeps the key is refused, and the loader returns `ErrKeyUnreadable`, never `ErrNotConfigured` and never an empty key. Pinned by `TestModelProvider_GetUnreadableKey`, `TestModelProvider_PutKeepingUnreadableKey` (Task 2) and `TestLoadConfig_UnreadableKey` (Task 3).
3. **A key pasted with a trailing newline or spaces**, the usual shape of a copied key: it is trimmed before it is stored; a key with whitespace inside it, or one holding mask characters (the admin typed after the mask), is refused with `model_provider_key_invalid`. Pinned by `TestValidateModelProviderKey` (Task 1) and `TestModelProvider_PutTrimsKey` (Task 2).
4. **A base URL the client would misuse**: `ftp://…`, a URL with `user:pass@`, a query or a fragment, or a bare host with no scheme. Each is refused with `model_provider_base_url_invalid` on save; none reaches the SDK. Pinned by `TestModelProviderConfig_Validate` (Task 1).
5. **The model's answer is cut off or is not the JSON asked for** (`stop_reason: max_tokens`, no text block, text that does not parse): the call returns a `KindBadOutput` error, never a partial document the caller would unmarshal into an empty findings list. Pinned by `TestClient_JSON_BadOutput` (Task 3).
6. **An SDK error carries the request**: the client's errors are built from the status and the provider's message only, so the `x-api-key` header never reaches a log through `%v`. Pinned by `TestClient_ErrorsNeverCarryTheKey` (Task 3).

---

### Task 1: The setting's model: type, validation and masking

**Files:**
- Create: `api/internal/model/model_provider.go`
- Test: `api/internal/model/model_provider_test.go`

**Interfaces:**
- Consumes: `model.PasswordMask`, `model.NewKeyedError(sentinel, key, msg, params)`, `model.ErrValidation`.
- Produces:
  - `const SettingModelProvider = "model_provider"`, `const ModelProviderAnthropic = "anthropic"`, `const DefaultModelProviderModel = "claude-haiku-5-5"`
  - `type ModelProviderConfig struct { Provider string; Model string; BaseURL string; APIKey string }` with JSON tags `provider`, `model`, `base_url`, `api_key`
  - `func (c ModelProviderConfig) Normalized() ModelProviderConfig`
  - `func (c ModelProviderConfig) Validate() error`
  - `func ValidateModelProviderKey(key string) error`
  - `func MaskModelProviderValue(raw json.RawMessage) json.RawMessage`

- [ ] **Step 1: Write the failing tests**

`TestModelProviderConfig_Normalized`: `{Provider: "", Model: "  ", BaseURL: " https://gw.example/ ", APIKey: "x"}.Normalized()` equals `{Provider: "anthropic", Model: "claude-haiku-5-5", BaseURL: "https://gw.example/", APIKey: "x"}` (provider and model fall back to the defaults when blank; every field but `APIKey` is trimmed; `APIKey` is untouched, since it holds ciphertext).

`TestModelProviderConfig_Validate`, a table over a normalized config; `wantKey` is what `model.ErrorKey(err)` returns, `""` for no error, and every error must satisfy `errors.Is(err, model.ErrValidation)`:

| Provider | Model | BaseURL | wantKey |
|---|---|---|---|
| `anthropic` | `claude-haiku-5-5` | `` | `` |
| `anthropic` | `us.anthropic.claude-haiku-5-5-v1:0` | `http://model-stub:8080` | `` |
| `anthropic` | `team/claude-haiku@prod` | `https://gw.example/anthropic/` | `` |
| `openai` | `claude-haiku-5-5` | `` | `model_provider_provider_invalid` |
| `anthropic` | `claude haiku` | `` | `model_provider_model_invalid` |
| `anthropic` | `-claude` | `` | `model_provider_model_invalid` |
| `anthropic` | 101 × `a` | `` | `model_provider_model_invalid` |
| `anthropic` | `claude-haiku-5-5` | `gw.example` | `model_provider_base_url_invalid` |
| `anthropic` | `claude-haiku-5-5` | `ftp://gw.example` | `model_provider_base_url_invalid` |
| `anthropic` | `claude-haiku-5-5` | `https://user:pw@gw.example` | `model_provider_base_url_invalid` |
| `anthropic` | `claude-haiku-5-5` | `https://gw.example/?k=v` | `model_provider_base_url_invalid` |
| `anthropic` | `claude-haiku-5-5` | `https://gw.example/#x` | `model_provider_base_url_invalid` |
| `anthropic` | `claude-haiku-5-5` | `https://` | `model_provider_base_url_invalid` |
| `anthropic` | `claude-haiku-5-5` | `https://gw.example/` + 500 × `a` | `model_provider_base_url_invalid` |

`TestValidateModelProviderKey`: `sk-ant-api03-abc_DEF-123` passes; `""`, `"sk ant"`, `"sk-ant\n123"`, `"sk-ant\t"`, `"••••••••x"`, `"sk-\x00"` and a 513-byte key each return `model_provider_key_invalid` (the function does not trim: the caller does).

`TestMaskModelProviderValue`:

```go
got := MaskModelProviderValue(json.RawMessage(`{"provider":"anthropic","model":"m","base_url":"","api_key":"Q0lQSEVS"}`))
// got unmarshals to ModelProviderConfig{Provider: "anthropic", Model: "m", APIKey: PasswordMask}
// and bytes.Contains(got, []byte("Q0lQSEVS")) is false
```

and: an empty `api_key` stays `""`; a value that is not a JSON object (`"oops"`, `null`, `{bad`) comes back as `{}`, never as the input.

- [ ] **Step 2: Run them and see them fail**

Run: `loom job run -d "model tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/model/ -run "ModelProvider" -race'`
Expected: FAIL, the names are undefined.

- [ ] **Step 3: Implement `api/internal/model/model_provider.go`**

The rules the table pins: the model matches `^[A-Za-z0-9][A-Za-z0-9._:@/-]{0,99}$`; the base URL is empty or at most 500 bytes and parses (`net/url`) with scheme `http` or `https`, a non-empty host, no userinfo, no query and no fragment; the key is 1 to 512 bytes with no Unicode whitespace, no control character and no `•`. `Validate` does not look at `APIKey`. Each error is `NewKeyedError(ErrValidation, "<key>", "<english sentence>", nil)`, with these messages (they are the English locale strings in Task 2):

| key | message |
|---|---|
| `model_provider_provider_invalid` | `The model provider must be anthropic.` |
| `model_provider_model_invalid` | `The model name can hold letters, digits and . _ : @ / - only, up to 100 characters.` |
| `model_provider_base_url_invalid` | `The base URL must be an http or https address with no sign-in, query or fragment.` |
| `model_provider_key_invalid` | `The API key can't contain spaces or line breaks. Paste the key on its own.` |

- [ ] **Step 4: Run the tests and see them pass**

Run: the Step 2 command. Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/model/model_provider.go api/internal/model/model_provider_test.go
git commit -m "[ADEVT-597] Model provider setting: the config type, its validation and its mask" -- api/internal/model/model_provider.go api/internal/model/model_provider_test.go
```

---

### Task 2: The setting's own routes, and the generic routes kept away from it

**Files:**
- Modify: `api/internal/service/system_setting.go` (three new methods; `Set` at line 69 and `Delete` at line 187 refuse the key)
- Modify: `api/internal/handler/system_setting.go` (three new handlers after `SetSMTP`; `toSystemSettingResponse` at line 55 masks)
- Modify: `api/cmd/server/main.go:1168-1187` (the route block)
- Modify: `web/src/i18n/{ar,de,en,es,fr,ja,ko,pt,zh}.json` (six `errors.*` keys each)
- Test: `api/internal/handler/system_setting_model_provider_test.go` (new), `api/internal/service/system_setting_test.go`

**Interfaces:**
- Consumes: everything Task 1 produces; `h.encryptor` (`*crypto.Encryptor`, `Encrypt`/`Decrypt`); `handleSystemSettingError`; `writeData`.
- Produces:
  - `func (s *SystemSettingService) GetModelProvider(ctx context.Context, info *model.AuthInfo) (cfg model.ModelProviderConfig, stored bool, err error)`: the stored config, key still ciphertext; when nothing is stored, `stored` is false and `cfg` is `ModelProviderConfig{}.Normalized()`.
  - `func (s *SystemSettingService) SetModelProvider(ctx context.Context, info *model.AuthInfo, cfg model.ModelProviderConfig) (model.ModelProviderConfig, error)`: `cfg.APIKey` is ciphertext; normalizes, validates, refuses an empty `APIKey` with `model_provider_key_required`, upserts, logs the key name only. It does not call `onChange`: the value holds ciphertext and nothing listens for this key.
  - `func (s *SystemSettingService) DeleteModelProvider(ctx context.Context, info *model.AuthInfo) error`: deleting a setting that is not there is not an error.
  - Routes `GET`, `PUT`, `DELETE /api/v1/admin/settings/model_provider`. The read and the write answer `{"data": {"provider","model","base_url","api_key","key_unreadable"}}`, where `api_key` is `••••••••` when a readable key is stored and `""` otherwise, and `key_unreadable` is true only when a key is stored and does not decrypt. The delete answers 204.
  - Plan 2 adds its "the switch is on" guard inside `DeleteModelProvider`, which is why a delete has no other way in.

- [ ] **Step 1: Write the failing handler tests**

In the new test file, a router helper modelled on `issueSyncRouter` (`api/internal/handler/system_setting_test.go:740`): `modelProviderRouter(t) (http.Handler, *mockSystemSettingRepo, *crypto.Encryptor)`, registering `/` → `h.List`, `/model_provider` (GET `h.GetModelProvider`, PUT `h.SetModelProvider`, DELETE `h.DeleteModelProvider`) and then the generic `/{key}` routes, in main.go's order, so a static path that lost to `/{key}` would show. Helpers `mpPut(r, body, ctx)`, `mpGet(r, ctx)`, `mpStored(t, repo) model.ModelProviderConfig`. Tests, each through `r.ServeHTTP`:

- `TestModelProvider_GetDefaults`: nothing stored → 200, `provider == "anthropic"`, `model == "claude-haiku-5-5"`, `base_url == ""`, `api_key == ""`, `key_unreadable == false`.
- `TestModelProvider_PutStoresCiphertext`: PUT `{"provider":"anthropic","model":"claude-haiku-5-5","base_url":"","api_key":"sk-ant-test-1"}` → 200 with `api_key == "••••••••"`; the stored `APIKey` is not `sk-ant-test-1`, `enc.Decrypt(stored.APIKey) == "sk-ant-test-1"`, and the response body does not contain `sk-ant-test-1` or the stored ciphertext.
- `TestModelProvider_PutKeepsKey`: after a first save, PUT with `"api_key":"••••••••"` and `"model":"claude-sonnet-5-5"`, then again with `"api_key":""` → both 200; the stored ciphertext is byte-for-byte the first save's and the stored model is the new one.
- `TestModelProvider_PutReplacesKey`: a second PUT with `"api_key":"sk-ant-test-2"` → the stored key decrypts to `sk-ant-test-2`.
- `TestModelProvider_PutTrimsKey`: `"api_key":"  sk-ant-test-1\n"` → 200, decrypts to `sk-ant-test-1`.
- `TestModelProvider_PutWithoutKeyWhenNoneStored`: nothing stored; `"api_key":""` and `"api_key":"••••••••"` → each 400 with `error_key == "model_provider_key_required"`, and the repo still holds no `model_provider`.
- `TestModelProvider_PutValidation`, a table → 400 and the key: `"provider":"openai"` → `model_provider_provider_invalid`; `"model":"a b"` → `model_provider_model_invalid`; `"base_url":"ftp://x"` → `model_provider_base_url_invalid`; `"api_key":"sk ant"` → `model_provider_key_invalid`; `"api_key":"••••••••x"` → `model_provider_key_invalid`. A body that is not JSON → 400. Nothing is stored in any case.
- `TestModelProvider_PutDefaultsBlankFields`: `{"api_key":"sk-ant-test-1"}` alone → 200, stored provider `anthropic`, model `claude-haiku-5-5`.
- `TestModelProvider_GetUnreadableKey`: store a config whose `APIKey` is `"not-ciphertext"` → GET 200 with `api_key == ""` and `key_unreadable == true`.
- `TestModelProvider_PutKeepingUnreadableKey`: same stored value; PUT with `"api_key":""` → 400 `model_provider_key_required`; PUT with a new key → 200 and it decrypts.
- `TestModelProvider_Delete`: after a save, DELETE → 204, the repo holds no `model_provider`, GET returns the defaults; a second DELETE → 204.
- `TestModelProvider_NonAdmin`: GET, PUT and DELETE with `sysUserCtx()` → 403 each; a request with no auth info → 401.
- `TestModelProvider_GenericReadMasks`: after a save, `GET /api/v1/admin/settings` and the entry for `model_provider` has `value.api_key == "••••••••"`; the whole body does not contain the stored ciphertext. Calling `h.Get` directly with `withChiParam(sysAdminCtx(), "key", "model_provider")` (the router sends that path to the dedicated handler, so this is the only way to reach the generic one) → the same mask.
- `TestModelProvider_GenericWriteRefused`: `h.Set` and `h.Delete` called directly with the chi param `key = model_provider` → 400 with `error_key == "model_provider_generic_write"`; a stored config is unchanged after both.

Read the error key as the existing tests do (`api/internal/handler/system_setting_test.go:316`): unmarshal into `struct{ Error struct{ ErrorKey string `json:"error_key"` } `json:"error"` }`.

In `api/internal/service/system_setting_test.go`, `TestSetModelProvider_RequiresAdmin` (a non-admin `AuthInfo` → `model.ErrForbidden` from all three new methods, nothing stored) and `TestSetModelProvider_EmptyKeyRefused` (an admin, `APIKey: ""` → `model_provider_key_required`), since the service is the layer the rule lives in.

- [ ] **Step 2: Run them and see them fail**

Run: `loom job run -d "settings handler tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/handler/ ./internal/service/ -run "ModelProvider" -race'`
Expected: FAIL to compile: `h.GetModelProvider` and the service methods are undefined.

- [ ] **Step 3: Implement the service methods and the refusals**

`SetModelProvider`, `GetModelProvider` and `DeleteModelProvider` as the Interfaces block says, writing through `s.settings` directly. `Set` and `Delete` return `model.NewKeyedError(model.ErrValidation, "model_provider_generic_write", "The model provider is saved and removed through its own settings card.", nil)` for `key == model.SettingModelProvider`, straight after `requireAdmin`. `model_provider_key_required` carries the message `Enter the API key.`

- [ ] **Step 4: Implement the handlers, the mask and the routes**

`SetModelProvider` (handler), in this order: decode; `strings.TrimSpace` the key; `cfg = cfg.Normalized()`; `cfg.Validate()`; then the key: if it is empty or equals `model.PasswordMask`, read the stored config and reuse its ciphertext only if it decrypts, otherwise `model_provider_key_required`; else `model.ValidateModelProviderKey` and `h.encryptor.Encrypt`. Validation runs before any read or encryption, so a bad field never costs a database call. Both handlers build the response from one helper, `modelProviderResponse(cfg, h.encryptor)`, which decides `api_key` and `key_unreadable` by trying `Decrypt`; a failed decrypt is logged at warn with the setting's key name and no value. `toSystemSettingResponse` passes `model_provider`'s value through `model.MaskModelProviderValue`. In `main.go`, add the `/model_provider` route block between `/github_issue_sync` and `/oauth_config/{provider}`, before `/{key}`.

- [ ] **Step 5: Run the tests and see them pass**

Run: the Step 2 command, then the two packages whole (`go test ./internal/handler/ ./internal/service/ -race`). Expected: PASS.

- [ ] **Step 6: Add the six error strings to every locale**

`errors.model_provider_provider_invalid`, `…_model_invalid`, `…_base_url_invalid`, `…_key_invalid`, `…_key_required`, `…_generic_write` in each of the nine files, next to `errors.assistant_auth_invalid`; English is the message from Task 1's table and Step 3, the other eight translated.

Run: `loom job run -d "i18n completeness" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/i18n/i18n.test.ts'`
Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add api/internal/service/system_setting.go api/internal/service/system_setting_test.go api/internal/handler/system_setting.go api/internal/handler/system_setting_model_provider_test.go api/cmd/server/main.go web/src/i18n
git commit -m "[ADEVT-597] Model provider setting: its own admin routes, key encrypted and masked; generic routes refuse it"
```

---

### Task 3: The Go model client

**Files:**
- Create: `api/internal/modelprovider/config.go`, `api/internal/modelprovider/client.go`, `api/internal/modelprovider/errors.go`
- Modify: `api/go.mod`, `api/go.sum`
- Test: `api/internal/modelprovider/config_test.go`, `api/internal/modelprovider/client_test.go`

**Interfaces:**
- Consumes: `model.SettingModelProvider`, `model.ModelProviderConfig`, `model.SystemSetting`, `model.ErrNotFound`.
- Produces (plan 2's worker task is the caller, and declares its own one-method interface over `*Client`):

```go
type SettingsReader interface {
	Get(ctx context.Context, key string) (*model.SystemSetting, error)
}
type Decryptor interface {
	Decrypt(encoded string) (string, error)
}

var ErrNotConfigured = errors.New("model provider is not configured")
var ErrKeyUnreadable = errors.New("model provider key cannot be decrypted")

// Config is the stored setting with the key in clear. Never log it.
type Config struct{ Provider, Model, BaseURL, APIKey string }

func LoadConfig(ctx context.Context, settings SettingsReader, dec Decryptor) (Config, error)

const DefaultRequestTimeout = 2 * time.Minute

func New(cfg Config, opts ...option.RequestOption) *Client

type Request struct {
	System    string
	User      string
	Schema    map[string]any // a JSON schema object, additionalProperties false throughout
	MaxTokens int64
}
type Usage struct{ InputTokens, OutputTokens int64 }

func (c *Client) JSON(ctx context.Context, req Request) (json.RawMessage, Usage, error)

type Kind string
const (
	KindKeyRejected Kind = "key_rejected" // 401, 403
	KindBilling     Kind = "billing"      // 402
	KindNoSuchModel Kind = "no_such_model" // 404
	KindRateLimited Kind = "rate_limited" // 429
	KindUnavailable Kind = "unavailable"  // 5xx, a transport error, a request timeout
	KindBadRequest  Kind = "bad_request"  // any other 4xx: an input too large, a schema the API refuses
	KindRefused     Kind = "refused"      // stop_reason refusal
	KindBadOutput   Kind = "bad_output"   // cut off, no text, or not JSON
)
type Error struct {
	Kind    Kind
	Status  int    // 0 when no response arrived
	Message string // the provider's error message, cut to 300 bytes
}
func (e *Error) Error() string
// ProviderLevel reports a failure of the key, the account, the model name or the
// provider itself: every call would fail the same way, so the caller stops its
// tick and spends no attempt on the item (spec §7.3). True for KindKeyRejected,
// KindBilling, KindNoSuchModel, KindRateLimited and KindUnavailable.
func (e *Error) ProviderLevel() bool
```

SDK names, read from the module's source at v2.20.0 (`message.go`, `option/requestoption.go`, `internal/apierror/apierror.go`): `anthropic.NewClient(opts...)`; `option.WithoutEnvironmentDefaults()`, `option.WithAPIKey`, `option.WithBaseURL`, `option.WithRequestTimeout`, `option.WithMaxRetries` (the SDK's default is 2); `client.Messages.New(ctx, anthropic.MessageNewParams{Model, MaxTokens, System []anthropic.TextBlockParam, Messages []anthropic.MessageParam, OutputConfig: anthropic.OutputConfigParam{Format: anthropic.JSONOutputFormatParam{Schema: map[string]any}}})`; `anthropic.NewUserMessage(anthropic.NewTextBlock(text))`; `message.StopReason` against `anthropic.StopReasonRefusal` and `anthropic.StopReasonMaxTokens`; `block.AsAny().(anthropic.TextBlock)` and its `Text`; `message.Usage.InputTokens`/`OutputTokens`; `errors.As(err, &apiErr)` with `var apiErr *anthropic.Error`, then `apiErr.StatusCode` and `apiErr.Message`. If the compiler disagrees with a name here, the module source in `$(go env GOMODCACHE)` decides, not this list.

- [ ] **Step 1: Add the dependency**

Run: `nix develop -c sh -c 'cd api && go get github.com/anthropics/anthropic-sdk-go/v2@v2.20.0'`, then after Step 4 `go mod tidy`.
Check: in `git diff api/go.mod` the `go 1.25.5` line is unchanged and there is no `toolchain` line; otherwise stop (Global Constraints). If an existing requirement's version moved, name it in the commit message.

- [ ] **Step 2: Write the failing config tests**

With a map-backed `SettingsReader` and the real `crypto.Encryptor` (built as `testEncryptor` does in `api/internal/handler/system_setting_test.go:69`):

- `TestLoadConfig`: a stored config with an encrypted key → `Config{Provider: "anthropic", Model: "claude-haiku-5-5", BaseURL: "http://stub:8080", APIKey: "sk-ant-test-1"}`.
- `TestLoadConfig_NotConfigured`: no setting (the reader returns `model.ErrNotFound`), and a stored config with an empty `api_key` → `errors.Is(err, ErrNotConfigured)` for both.
- `TestLoadConfig_UnreadableKey`: `api_key` that does not decrypt → `errors.Is(err, ErrKeyUnreadable)`, not `ErrNotConfigured`, and the returned `Config` is zero.
- `TestLoadConfig_ReaderError`: the reader returns another error → it is wrapped (`errors.Is` finds it) and is neither sentinel.
- `TestLoadConfig_BadJSON`: a stored value that is not an object → an error that is neither sentinel.
- `TestLoadConfig_DefaultsModel`: a stored config with a blank `model` → `Model == "claude-haiku-5-5"`.

- [ ] **Step 3: Write the failing client tests**

A stub in the test file, as `serve(t, h)` is in `api/internal/graphiti/client_test.go`: an `httptest.Server` whose handler records the request and writes a canned answer. `okMessage(text, stopReason string)` returns a Messages API response body (`{"id":"msg_1","type":"message","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"text","text":<text>}],"stop_reason":<stopReason>,"stop_sequence":null,"usage":{"input_tokens":12,"output_tokens":7}}`), and `apiError(status int, typ, msg string)` an error body (`{"type":"error","error":{"type":<typ>,"message":<msg>}}`). Every client in the tests is `New(Config{Model: "claude-haiku-5-5", BaseURL: srv.URL, APIKey: "sk-ant-test-1"}, option.WithMaxRetries(0))`.

- `TestClient_JSON`: the stub answers `okMessage(`{"findings":[]}`, "end_turn")` to `JSON(ctx, Request{System: "SYS", User: "USR", Schema: schema, MaxTokens: 2048})`. The result is `json.RawMessage(`{"findings":[]}`)` and `Usage{12, 7}`. The recorded request is `POST /v1/messages` with header `x-api-key: sk-ant-test-1`, and its JSON body has `model == "claude-haiku-5-5"`, `max_tokens == 2048`, `system[0].text == "SYS"`, `messages[0].role == "user"` with the text `USR`, `output_config.format.type == "json_schema"` and `output_config.format.schema` deep-equal to the `Schema` passed.
- `TestClient_IgnoresEnvironment`: `t.Setenv("ANTHROPIC_API_KEY", "sk-env")`, `t.Setenv("ANTHROPIC_BASE_URL", "http://127.0.0.1:1")`, `t.Setenv("ANTHROPIC_AUTH_TOKEN", "tok-env")` → the call still reaches the stub, with `x-api-key: sk-ant-test-1` and no `Authorization` header.
- `TestClient_DefaultBaseURL`: `New(Config{BaseURL: ""})` does not panic and, with a double passed through `option.WithHTTPClient` (its `Do` records the request and returns an error), the request's URL is `https://api.anthropic.com/v1/messages`; nothing goes on the wire.
- `TestClient_JSON_Errors`, a table of stub answers → `*Error` kind, `Status`, and `ProviderLevel()`:

| stub answers | Kind | ProviderLevel |
|---|---|---|
| 401 `authentication_error` | `KindKeyRejected` | true |
| 403 `permission_error` | `KindKeyRejected` | true |
| 402 `billing_error` | `KindBilling` | true |
| 404 `not_found_error` | `KindNoSuchModel` | true |
| 429 `rate_limit_error` | `KindRateLimited` | true |
| 500 `api_error` | `KindUnavailable` | true |
| 529 `overloaded_error` | `KindUnavailable` | true |
| 400 `invalid_request_error` | `KindBadRequest` | false |
| 413 `request_too_large` | `KindBadRequest` | false |
| the server closes the connection | `KindUnavailable`, `Status == 0` | true |

- `TestClient_JSON_Refused`: `okMessage("", "refusal")` → `KindRefused`, not provider-level.
- `TestClient_JSON_BadOutput`: `okMessage(`{"findings":[`, "max_tokens")`; `okMessage("Here you go", "end_turn")`; a response whose `content` is `[]` → each `KindBadOutput`, a nil `RawMessage`, not provider-level.
- `TestClient_JSON_ContextCancelled`: a context cancelled before the call → `errors.Is(err, context.Canceled)`, and `errors.As(err, new(*Error))` is false, so a worker shutting down is not recorded as the provider failing.
- `TestClient_ErrorsNeverCarryTheKey`: for every row of the error table, `fmt.Sprintf("%v %+v", err, err)` does not contain `sk-ant-test-1`; and a 401 whose `message` is 2,000 bytes long yields `len(e.Message) <= 300`.
- `TestClient_JSON_RequestValidation`: an empty `User`, a nil `Schema` or `MaxTokens <= 0` → an error before any request is sent (the stub records none); it is not an `*Error`.

- [ ] **Step 4: Run them and see them fail**

Run: `loom job run -d "modelprovider tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/modelprovider/ -race -cover'`
Expected: FAIL to compile.

- [ ] **Step 5: Implement the package**

`New` builds the SDK client with, in order, `option.WithoutEnvironmentDefaults()`, `option.WithAPIKey(cfg.APIKey)`, `option.WithRequestTimeout(DefaultRequestTimeout)`, `option.WithBaseURL(cfg.BaseURL)` only when it is set, then the caller's `opts`, so a test's options win. `JSON` omits `System` when the string is empty. The error mapping is one function from `error` to `error`: a context error from the caller's `ctx` is returned wrapped as it is; an `*anthropic.Error` maps by `StatusCode` as the table has it; anything else is `KindUnavailable` with `Status` 0 and a fixed message (`the provider could not be reached`), not the transport error's text, which can hold the URL. `Error.Error()` reads `model provider: <kind> (<status>): <message>`.

- [ ] **Step 6: Run the tests and see them pass**

Run: the Step 4 command. Expected: PASS, coverage at 80% or more for the package.

- [ ] **Step 7: Tidy, check the module file, and commit**

Run: `nix develop -c sh -c 'cd api && go mod tidy'`, then `git diff api/go.mod` (Step 1's check again), then `loom job run -d "api build" --mem 3 -- nix develop -c sh -c 'cd api && go build ./...'`.

```bash
git add api/go.mod api/go.sum api/internal/modelprovider
git commit -m "[ADEVT-597] Model client: one structured-output call to the provider, with typed failures"
```

---

### Task 4: The Model provider card

**Files:**
- Create: `web/src/utils/modelProviderForm.ts`, `web/src/utils/modelProviderForm.test.ts`, `web/src/components/modelProvider/ModelProviderCard.tsx`
- Modify: `web/src/api/systemSettings.ts` (after `testSMTPConfig`), `web/src/hooks/useSystemSettings.ts` (after `useTestSMTP`), `web/src/pages/SystemIntegrationsPage.tsx` (render the card after the SMTP card), `web/src/i18n/{ar,de,en,es,fr,ja,ko,pt,zh}.json`

**Interfaces:**
- Consumes: Task 2's routes and response shape; `getLocalizedError` (`web/src/utils/apiError.ts`); `Input`, `Button`, `Modal`, `Spinner` from `web/src/components/ui/`.
- Produces:

```ts
// web/src/api/systemSettings.ts
export interface ModelProviderConfig {
  provider: string
  model: string
  base_url: string
  api_key: string
  key_unreadable?: boolean
}
export async function getModelProvider(): Promise<ModelProviderConfig>
export async function setModelProvider(config: ModelProviderConfig): Promise<ModelProviderConfig>
export async function deleteModelProvider(): Promise<void>

// web/src/hooks/useSystemSettings.ts; query key ['system-settings', 'model_provider']
export function useModelProvider()
export function useSetModelProvider()
export function useDeleteModelProvider()

// web/src/utils/modelProviderForm.ts
export const API_KEY_MASK = '••••••••'
export interface ModelProviderDraft { model: string; baseUrl: string; apiKey: string; keyTouched: boolean }
export function draftFrom(saved: ModelProviderConfig): ModelProviderDraft
export function keyStored(saved: ModelProviderConfig): boolean
export function isDirty(draft: ModelProviderDraft, saved: ModelProviderConfig): boolean
export function canSave(draft: ModelProviderDraft, saved: ModelProviderConfig): boolean
export function toPayload(draft: ModelProviderDraft, saved: ModelProviderConfig): ModelProviderConfig
```

Test ids the E2E spec (Task 5) uses: `model-provider-card`, `model-provider-model`, `model-provider-key`, `model-provider-base-url`, `model-provider-save`, `model-provider-remove`, `model-provider-remove-confirm`, `model-provider-key-status`, `model-provider-error`.

- [ ] **Step 1: Write the failing helper tests** (`web/src/utils/modelProviderForm.test.ts`, Vitest, no DOM)

```ts
const none: ModelProviderConfig = { provider: 'anthropic', model: 'claude-haiku-5-5', base_url: '', api_key: '' }
const saved: ModelProviderConfig = { ...none, api_key: API_KEY_MASK }
const unreadable: ModelProviderConfig = { ...none, key_unreadable: true }

expect(draftFrom(saved)).toEqual({ model: 'claude-haiku-5-5', baseUrl: '', apiKey: '', keyTouched: false })
expect(keyStored(saved)).toBe(true)
expect(keyStored(none)).toBe(false)
expect(keyStored(unreadable)).toBe(false)

// nothing stored: a key is needed before Save
expect(canSave(draftFrom(none), none)).toBe(false)
expect(canSave({ ...draftFrom(none), apiKey: ' sk-ant-1 ', keyTouched: true }, none)).toBe(true)
expect(canSave({ ...draftFrom(none), apiKey: '   ', keyTouched: true }, none)).toBe(false)
// a key stored: Save needs a change, and the key can stay as it is
expect(canSave(draftFrom(saved), saved)).toBe(false)
expect(canSave({ ...draftFrom(saved), model: 'claude-sonnet-5-5' }, saved)).toBe(true)
expect(canSave({ ...draftFrom(saved), model: '  ' }, saved)).toBe(false)
// the key field was cleared after touching it: that is not "remove the key"
expect(canSave({ ...draftFrom(saved), apiKey: '', keyTouched: true }, saved)).toBe(false)
// an unreadable key must be entered again
expect(canSave({ ...draftFrom(unreadable), model: 'x' }, unreadable)).toBe(false)

expect(toPayload({ ...draftFrom(saved), model: ' claude-sonnet-5-5 ', baseUrl: ' http://gw/ ' }, saved))
  .toEqual({ provider: 'anthropic', model: 'claude-sonnet-5-5', base_url: 'http://gw/', api_key: API_KEY_MASK })
expect(toPayload({ ...draftFrom(none), apiKey: ' sk-ant-1\n', keyTouched: true }, none).api_key).toBe('sk-ant-1')
expect(isDirty(draftFrom(saved), saved)).toBe(false)
expect(isDirty({ ...draftFrom(saved), baseUrl: 'http://gw/' }, saved)).toBe(true)
```

- [ ] **Step 2: Run them and see them fail**

Run: `loom job run -d "model provider form tests" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/modelProviderForm.test.ts'`
Expected: FAIL, the module does not exist.

- [ ] **Step 3: Implement the helper, the API functions and the hooks**

The API functions and hooks mirror `getSMTPConfig`/`setSMTPConfig` and `useSMTPConfig`/`useSetSMTPConfig`; the delete mutation invalidates the same query key.

- [ ] **Step 4: Run the helper tests and see them pass**

Run: the Step 2 command. Expected: PASS.

- [ ] **Step 5: Build the card and add its strings**

A plain card (`rounded-lg border border-gray-200 dark:border-gray-700 p-6`, `data-testid="model-provider-card"`), always open, with no enable switch: this card only holds the credential, and the feature that uses it gets its own switch on the Features page in plan 2. Do not use `ExpandableConfigCard`, whose switch is not optional. Contents, top to bottom: the title and description; a status line (`model-provider-key-status`) reading one of the three status strings; the Model input; the API key input (`type="password"`, `autoComplete="off"`), which shows the mask while a key is stored and untouched and empties on first focus, as the SMTP password field does (`web/src/pages/SystemIntegrationsPage.tsx:194-203`); the Base URL input with its hint; the save error from `getLocalizedError(err, t, 'admin.integrations.modelProvider.saveError')` in `model-provider-error`; Save (disabled unless `canSave`, shows the saved message for two seconds after a save) and, only while `keyStored(saved) || saved.key_unreadable`, Remove, which opens a `Modal` whose confirm button (`model-provider-remove-confirm`) calls the delete mutation. The whole card renders a `Spinner` while the query loads. After a save or a remove the draft resets from the refetched config.

Strings, under `admin.integrations.modelProvider.` in all nine locales (English below, the rest translated):

| key | English |
|---|---|
| `title` | `Model provider` |
| `description` | `The API key Weaver's own features use to call a language model. It is stored encrypted and never shown again.` |
| `statusNone` | `No key saved.` |
| `statusSaved` | `A key is saved.` |
| `statusUnreadable` | `The saved key can't be read, because the server's secret has changed since it was saved. Enter the key again.` |
| `model` | `Model` |
| `apiKey` | `Anthropic API key` |
| `apiKeyPlaceholder` | `sk-ant-…` |
| `baseUrl` | `Base URL (optional)` |
| `baseUrlHint` | `Leave empty to call Anthropic directly. Set it to send calls through a gateway.` |
| `saved` | `Model provider saved.` |
| `saveError` | `Failed to save the model provider.` |
| `remove` | `Remove key` |
| `removeTitle` | `Remove the model provider key?` |
| `removeBody` | `Weaver deletes the saved key and model. Features that call the model stop until a key is saved again.` |
| `removeError` | `Failed to remove the model provider.` |

- [ ] **Step 6: Lint, typecheck and run the web tests**

Run: `loom job run -d "web lint, typecheck, vitest" --mem 3 -- nix develop -c sh -c 'cd web && npm run lint && npm run typecheck && npx vitest run'`
Expected: PASS, the `i18n completeness` suite included.

- [ ] **Step 7: Commit**

```bash
git add web/src/utils/modelProviderForm.ts web/src/utils/modelProviderForm.test.ts web/src/components/modelProvider web/src/api/systemSettings.ts web/src/hooks/useSystemSettings.ts web/src/pages/SystemIntegrationsPage.tsx web/src/i18n
git commit -m "[ADEVT-597] Model provider card on System Settings, Integrations"
```

---

### Task 5: The card end to end, and the architecture note

**Files:**
- Create: `test/e2e/tests/admin/model-provider.spec.ts`
- Modify: `test/e2e/lib/api.ts` (after `resetSMTPConfig`, line 984), `docs/ARCHITECTURE.md` (a `### Model provider` section after `### AI assistant`, line 555)

**Interfaces:**
- Consumes: Task 4's test ids; Task 2's routes.
- Produces: in `test/e2e/lib/api.ts`, `getModelProvider(request, adminToken)`, `setModelProvider(request, adminToken, config)`, `deleteModelProvider(request, adminToken)` and `getSystemSettingRaw(request, adminToken, key)` (a `GET /api/v1/admin/settings` filtered to one key, since `/admin/settings/model_provider` is the dedicated route). Plan 3's specs reuse the first three.

- [ ] **Step 1: Write the spec**

Model it on `test/e2e/tests/admin/smtp-config.spec.ts`: the admin `storageState` override, `test.describe.configure({ mode: 'serial' })` (the setting is global), `dismissWelcomeModal`, and `deleteModelProvider` in both `beforeAll` and `afterAll`. No call leaves the stack: nothing in this plan calls the model. Tests:

1. **Empty state:** `/admin/integrations` shows the card with Model `claude-haiku-5-5`, an empty key field, the status `No key saved.`, Save disabled and no Remove button.
2. **Save a key:** type `sk-ant-e2e-0001` into the key field → Save enables → click → `Model provider saved.` shows. After a reload the key field has the value `••••••••`, the status reads `A key is saved.`, and `getModelProvider` returns `api_key: '••••••••'`.
3. **The key never comes back:** `getSystemSettingRaw(…, 'model_provider')` has `value.api_key === '••••••••'`, and neither that response's text nor `getModelProvider`'s contains `sk-ant-e2e-0001`.
4. **Change the model, keep the key:** set Model to `claude-sonnet-5-5` without touching the key field → Save → reload → the model shows and the key field still shows the mask.
5. **A bad base URL is refused with its message:** type `ftp://gateway` → Save → `model-provider-error` shows `The base URL must be an http or https address with no sign-in, query or fragment.`, and `getModelProvider().base_url` is still `''`.
6. **Remove:** click Remove, confirm → the status reads `No key saved.`, the key field is empty, and `getModelProvider` returns `api_key: ''`.

- [ ] **Step 2: Run the spec in Docker**

Follow `docs/claude/e2e-one-spec-docker.md` (its own compose project name and `/tmp/e2e-auth-<you>`): `--project=setup` first, then `--project=admin --no-deps tests/admin/model-provider.spec.ts`, as one `loom job run -d "E2E model-provider spec" --lock weaver-e2e --mem 4 -- …` job.
Expected: 6 passed. If uploads or Postgres answer 500, check `df -h /tb` before anything else: that disk runs nearly full and Silo then refuses writes.

- [ ] **Step 3: Write the architecture section**

`### Model provider`, facts only, about 12 lines: the `model_provider` setting and its four fields; the key encrypted with `crypto.Encryptor` (derived from `JWT_SECRET`, so changing that secret leaves the key unreadable until it is entered again); the three routes and that the generic settings routes mask and refuse it; `api/internal/modelprovider` (`LoadConfig`, `Client.JSON`, the error kinds and which are provider-level); that the client ignores the `ANTHROPIC_*` environment; and that the assistant container and the Graphiti service still take their own keys from the environment.

Run: `loom job run -d "docs lint" --mem 3 -- nix develop -c make lint-docs`
Expected: PASS (it checks the section's paths and names resolve).

- [ ] **Step 4: Commit**

```bash
git add test/e2e/tests/admin/model-provider.spec.ts test/e2e/lib/api.ts docs/ARCHITECTURE.md
git commit -m "[ADEVT-597] Model provider: E2E for the card, and the architecture note"
```

- [ ] **Step 5: Run the whole suite once**

Run: `loom job run -d "make test" --mem 4 -- nix develop -c sh -c 'GOFLAGS=-p=2 make test'`
Expected: PASS. A failure in a package this plan did not touch is reported, not fixed here.

---

## Not in this plan

- The feature switch and its card on System Settings → Features, the queue, the check, findings and their API: plan 2. It also adds the guard that the key cannot be removed while the switch is on, inside `DeleteModelProvider`.
- A "test this key" button. The spec has none; plan 2's card shows a rejected key as the paused state.
- `MANUAL_INSTALL.md` and `RELEASE_NOTES.md`: plan 3, when there is a feature to describe.
- Moving the assistant's or Graphiti's key onto this setting: a spec non-goal.
