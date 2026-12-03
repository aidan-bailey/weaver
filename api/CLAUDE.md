# api

The Go module `github.com/aidan-bailey/weaver`: the HTTP API (`api/cmd/server`) and the async worker (`api/cmd/worker`) over the packages in `api/internal/`. Layout, the event flow and semantic search: [`docs/ARCHITECTURE.md`](../docs/ARCHITECTURE.md).

## Rules when modifying this package

### Layering and wiring

- **Keep dependencies pointing `handler → service → repository`, never back.** RBAC and business rules live in `service`, so a handler that reaches a repository directly skips authorization with no error. **Convention** — an endpoint that answers requests its caller has no right to.
- **Define an interface in the package that consumes it: `service` declares the repository interfaces and `repository` implements them.** A provider-side interface couples the layers and leaves `service` tests unable to mock without importing `repository`. **Convention** — service tests that need a database.
- **Inject dependencies through constructors: no global state, and no `init()` outside `main`.** A package-level value is shared by every parallel test, so `-race` runs pass or fail by order. **Convention** — flaky tests and hidden coupling.
- **Publish an event only under a name some `Task` in `api/internal/workers/` returns from `Name()`, registered with `dispatcher.Register(...)` in `api/cmd/worker/main.go`.** Nothing at compile time links the `Publish("<name>", evt)` string to `Name()`, so a typo or a missing registration drops the event silently. **Convention** — guide: [`docs/claude/adding-an-event.md`](../docs/claude/adding-an-event.md).
- **Parse Claude Code's `stream-json` only in `api/internal/assistant/runner`, and change `assistant.Event` (`api/internal/assistant/types.go`) together with `web/src/api/assistantTypes.ts` and `test/e2e/stubs/assistant/server.mjs`.** The API and the assistant panel depend on Weaver's event set, not Claude's, and nothing compiles across the three. **Convention** — a Claude Code upgrade, or an event field renamed on one side, that breaks the panel at runtime.

### Errors

- **Wrap every returned error with context: `fmt.Errorf("creating work item: %w", err)`.** A bare `return err` reaches the log with no clue which call failed, and `%v` breaks `errors.Is` against the sentinels in `api/internal/model/errors.go`. **Convention** — a 500 nobody can trace.
- **Return a user-facing validation error as `model.NewKeyedError(sentinel, "error_key", "english message", params)`, and send service errors through `writeErrorFromService` (`api/internal/handler/response.go`).** The handler extracts the key, which the web app translates; a plain error reaches every locale in English. **Convention** — untranslated error messages.
- **Name an error key in stable snake_case (`namespace_slug_reserved`, `project_key_in_use`), never rename one once released, and add `errors.<key>` to `web/src/i18n/en.json` and every other locale file.** The web app resolves the key through `getLocalizedError`, so a renamed or missing key falls back to the raw English message. **Enforced** for the other locales matching `en.json` by the `i18n completeness` suite (`web/src/i18n/i18n.test.ts`); **Convention** for the key reaching `en.json` and for renames — an English message in a translated UI.

### Go conventions

- **Log with zerolog only, through `log.Ctx(ctx)`.** The request logger in the context carries the request ID; a global logger drops it. **Convention** — log lines that can't be tied to a request.
- **Take `context.Context` as the first parameter everywhere (`_ context.Context` when unused).** Cancellation and the request logger travel in it; a function without one cuts both off for everything below it. **Convention** — work that outlives its request.
- **Write times to the database in UTC.** The frontend converts to the user's timezone; a local time stored once is shifted twice. **Convention** — timestamps off by the server's UTC offset.

### Data and identity

- **Address projects in URLs by key and items by per-project number (`/projects/:projectKey/items/:itemNumber`), never by UUID.** Clients, the MCP server and users' links are built on that shape. **Convention** — a route no client can construct.
- **Allocate a work item's number inside its insert, atomically per project.** Numbering in a separate read races under concurrent creates. **Convention** — duplicate item numbers.
- **Use UUIDv7 for time-ordered entities (work items, events) and UUIDv4 elsewhere.** A v7 ID sorts by creation time, which lets an ID stand in for "newer than" in cursors and tiebreaks; a v4 ID sorts randomly. **Convention** — time-ordered lists that interleave at random.
- **Paginate by cursor (the last item's ID), never by page number.** **Convention** — a pager that skips or repeats rows as items are inserted.
- **Filter every query on a soft-deletable table with `WHERE deleted_at IS NULL`.** Deletes only set `deleted_at`, so a missing filter shows deleted rows. **Convention** — deleted items reappearing in lists or counts.
- **Derive `resolved_at` and board columns from a status's category (`todo`, `in_progress`, `done`, `cancelled`), never from its name.** Workflows are user-defined, so names vary per project. **Convention** — items that never resolve in a custom workflow.
- **Set `EmailVerified` in an OAuth provider's `model.OAuthUserInfo` only from the IdP's own proof that the signer owns the address (Google's `verified_email`, Discord's `verified`, GitHub's verified emails), never for a free-text profile field such as Microsoft Graph's `mail`.** `findOrCreateOAuthUser` (`api/internal/service/auth.go`) links a verified email to the user who holds it and signs in as them. **Enforced** for Microsoft by `TestMicrosoftToOAuthUserInfo_EmailNeverVerified` and `TestOAuthCallback_MicrosoftMailMatchDoesNotSignInAsExistingUser`; **Convention** for a new provider — anyone who can set that field takes over the account, admins included.
- **Hash passwords with bcrypt and API keys (`wvk_<hex>`) with SHA-256; store neither in clear.** **Convention** — credentials readable from a database dump.
- **Key anything per client (rate limits, lockouts, audit IPs) by `clientIP` in `api/internal/middleware/ratelimit.go`, given `cfg.TrustedProxies`; never parse `X-Forwarded-For`, and never read `X-Real-IP` from an untrusted peer.** nginx's `$proxy_add_x_forwarded_for` passes through whatever the client sent, and a manual install exposes the API port, so either header lets one client pose as unlimited clients. **Enforced** for the auth limiter by `TestRateLimit_IgnoresSpoofedXForwardedFor` and `TestRateLimit_IgnoresXRealIPFromUntrustedPeer`; **Convention** elsewhere — a limit any client walks around.
- **Give a route that needs a body over `handler.DefaultMaxBodySize` its own cap with `r.With(middleware.MaxBodySize(n))` in `api/cmd/server/main.go`; never exempt a Content-Type, path or method from `middleware.BodyLimit`.** Handlers decode JSON without checking the Content-Type header, so an exemption keyed on anything the client sends lets any route take an unbounded body, and a handler's own `http.MaxBytesReader` can only lower the global cap, never raise it. **Enforced** for multipart by `TestBodyLimit_EnforcesLimitOnMultipart` and `TestLogin_MultipartContentTypeDoesNotLiftBodyLimit`; **Convention** for new upload routes — a few concurrent unauthenticated requests exhaust the API's memory.
- **Serialize a source repository only through `toSourceRepoResponse` (`api/internal/handler/source_repo.go`), and never add JSON tags to `model.SourceRepo`.** The struct carries the encrypted access token, and a tagged field ships it in every response that encodes the model. **Convention** — a credential in API responses and MCP output.
- **Add a work item list filter in every place [`docs/claude/adding-a-work-item-filter.md`](../docs/claude/adding-a-work-item-filter.md) lists, including the Go `model.SavedSearchFilters` struct.** That struct is typed, so a field missing from it is dropped when a saved search is stored. **Convention** — a filter that vanishes from saved searches.

### Tests

- **Test with in-package mocks of the consumer's interfaces and `httptest` for handlers, alongside the source; wire a chi router when the handler reads URL params.** `chi.URLParam` returns `""` without the router's context, so an unwired test exercises a different path. **Convention** — a handler test that passes against a missing-param branch.
- **Give every bug a client can trigger over HTTP a handler test that sends that request.** Handlers hold their own validation, auth checks and response shaping, which a service test skips. **Convention** — a regression test that passes while the endpoint stays broken.
- **Hold each package to 80%+ coverage, skipping only paths that need disproportionate machinery (transactional boundaries, platform-specific code) and saying why in the test file.** `make test-api` prints coverage per package. **Convention** — untested paths with no recorded reason.
