# test/e2e

Playwright end-to-end tests (`*.spec.ts`), organized by domain under `test/e2e/tests/`. Fixtures (`test/e2e/lib/fixtures.ts`) give each test an isolated `testUser` and `testProject`; `test/e2e/lib/api.ts` holds typed helpers that set up data through the API. Project order is declared in `test/e2e/playwright.config.ts`.

## Rules when modifying this package

- **Run the full suite with `make test-e2e`, and the dev server (`make test-e2e-dev`) only for targeted specs, with `BASE_URL=http://localhost:5173`.** Only the containerized stack serves the frontend from the API, so root routes like `/metrics` resolve; Vite proxies only `/api`, so admin and metrics specs get the SPA shell. **Convention** — failures that exist only on the dev server. Guide: [`docs/claude/e2e-dev-server.md`](../../docs/claude/e2e-dev-server.md).
- **Take users and projects from the `testUser` and `testProject` fixtures, and set up other data through the helpers in `test/e2e/lib/api.ts`; drive through the UI only the flow under test.** The main `chromium` project runs fully parallel, so shared users or projects race. **Convention** — flaky tests that fail only alongside others.
- **Put a spec that changes global state (system settings, SMTP, auth providers) under `test/e2e/tests/admin/`, and one that disables namespaces in a file named `namespace-toggle`.** The `admin` project runs before `chromium-setup`, and `namespace-toggle` after every other namespace spec; anywhere else it changes settings under parallel tests. **Convention** — intermittent failures in unrelated specs.
- **Exercise a bug visible in the UI with an E2E test of the UI flow, not only a test of the hook or API wrapper underneath.** **Convention** — a regression test that passes while the page stays broken.
- **Find fields by label with `getByLabel(..., { exact: true })`.** A loose match also hits a longer label that contains the shorter one. The exact match holds because `Input`/`Select` keep their required-field marker (`requiredMarker`) `aria-hidden`, out of the accessible name; a decoration added to every required field would break exact matches suite-wide. **Convention** — a spec that fills the wrong field.
