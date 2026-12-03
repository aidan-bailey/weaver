# web

The React frontend: Vite, TanStack Query and i18next, with sources under `web/src/` (path alias `@/` → `src/`). Vite proxies `/api` to `:8080` in dev; layout in [`docs/ARCHITECTURE.md`](../docs/ARCHITECTURE.md).

## Rules when modifying this package

### Strings and locales

- **Put every UI string in `web/src/i18n/en.json` and read it with `const { t } = useTranslation()` in the component that renders it; use `<Trans>` for JSX with embedded HTML.** A literal string never changes with the user's language. **Convention** — English text in a translated UI.
- **Add every key added to `en.json` to every other locale file in `web/src/i18n/`, keeping `{{var}}` placeholders, `<Trans>` tags and `_one`/`_other` plural suffixes.** **Enforced** by the `i18n completeness` suite (`web/src/i18n/i18n.test.ts`): missing and extra keys, placeholders, tags, empty and untranslated values.
- **Build module-level arrays that hold display strings inside the component body.** `t()` at module scope runs once, before the language is known, so the array never changes language. **Convention** — a menu stuck in the first language loaded.
- **Add a locale in all four places at once.** **Enforced** for the translation file's keys by the `i18n completeness` suite; **Convention** for the registration in `web/src/i18n/index.ts` and `web/src/contexts/LanguageContext.tsx` — a locale nobody can select. Guide: [`docs/claude/adding-a-locale.md`](../docs/claude/adding-a-locale.md).
- **Show an API error with `getLocalizedError(err, t, 'fallback.key')` from `web/src/utils/apiError.ts`, never by reading `error.message`.** The helper resolves `error_key` to a translation with params, then falls back to the raw message, then to the fallback key. **Convention** — English or empty error text.

### Navigation and the command palette

- **Make every navigable page and sidebar section reachable from the Cmd/Ctrl+K palette (`web/src/components/CommandPalette.tsx`) by adding it to the right builder in `web/src/utils/sidebarNav.ts`.** The sidebars and the palette's catalog (`web/src/utils/navigationCatalog.ts`) all render from those builders, so the builder is the whole edit. **Enforced** for builders wired into the catalog by `web/src/utils/navigationCatalog.test.ts`; **Convention** for a page with no sidebar entry, which needs a hand-written catalog entry. Guide: [`docs/claude/adding-a-page.md`](../docs/claude/adding-a-page.md).
- **Give a gated page the same gate in the catalog as in the sidebar and the route guard, using `isSystemAdmin`, `isCustomerOnly` or `isCustomerProject` from `web/src/utils/sidebarNav.ts`.** The user has no `isSystemAdmin` field (the gate is `global_role === 'admin'`), and a palette row that 403s on click is a bug. **Enforced** for the admin gate by `web/src/utils/navigationCatalog.test.ts`; **Convention** for the other gates.

### Components and feedback

- **Confirm a destructive action with `<Modal>` and cancel/confirm buttons, never `window.confirm()`.** A native dialog can't be styled or translated, and Playwright dismisses it by default, so an E2E test never sees the confirm step. **Convention** — an untranslated, unstyled prompt.
- **Show success as an inline green `<Check>` (lucide-react) through a `savedId` state cleared by `setTimeout` after about 2 s, never as a toast.** Toasts shift the layout. **Convention** — a page that jumps on save.
- **Put a settings page's Danger Zone last.** **Convention** — a destructive control above ordinary ones.
- **Never derive a visible label decoration from `required` in `Input`/`Select`; opt in per field with `requiredMarker` and mark the decoration `aria-hidden`.** A decoration changes the accessible name of every required field, breaking `getByLabel(..., { exact: true })` across the E2E suite. **Convention** — E2E failures in specs nobody touched.
- **Never use the native `title` attribute for a tooltip.** Wrap the trigger in `relative group/<name>` and render an absolutely positioned `<span>` with `pointer-events-none absolute ... px-2 py-1 text-xs text-white bg-gray-900 dark:bg-gray-700 rounded whitespace-nowrap opacity-0 group-hover/<name>:opacity-100 transition-opacity`; models: the pencil edit button in `web/src/pages/WorkItemDetailPage.tsx` and `web/src/components/AppSidebar.tsx`. **Convention** — a delayed, unstyled native tooltip.
- **Keep a component that observes a query mounted while that query is in error; change what it renders with a prop, never swap it for a spinner.** Remounting adds an observer, which refetches the errored query, so the swap loops forever. **Convention** — a page that spins forever on a 4xx; guide: [`docs/claude/query-error-remount-loop.md`](../docs/claude/query-error-remount-loop.md).
- **Clip overflow on an ancestor of the top bar or a desktop sidebar with `overflow-x-clip`, never `overflow-hidden`/`overflow-x-hidden`/`overflow-auto`.** The window is the page's scroller and both stay in view through `position: sticky` (`sticky-below-header` in `web/src/index.css`); any overflow but `visible` or `clip` makes the ancestor a scroll container, and they scroll away again. **Enforced** for the project and preferences pages by `test/e2e/tests/navigation/sticky-chrome.spec.ts`; **Convention** elsewhere — a sidebar that scrolls off one page only.
- **Convert times to the user's timezone only here; the API sends and stores UTC.** **Convention** — times shifted twice.

### Tests

- **Unit-test only pure modules, in `*.test.ts` beside the source; functional coverage comes from E2E (`test/e2e/`), not component tests.** Vitest runs with no DOM. **Convention** — component tests that need a DOM the config doesn't provide.
- **Keep a module a unit test imports free of `@/api/client`, directly or through its imports: `vi.mock` it, or move the pure part into a client-free module.** The client touches `localStorage` at import time, so the import throws under Vitest; this is why `toUrlSegment`/`fromUrlSegment` live in `web/src/utils/namespaceUrl.ts`, not `web/src/hooks/useNamespacePath.ts`, and why `web/src/utils/sidebarNav.ts` and `web/src/utils/navigationCatalog.ts` stay client-free. **Enforced** for the modules a suite imports, by that suite throwing on import; **Convention** for keeping them importable.
- **Keep `npm run lint` in `web/` passing; fix a finding, or turn a rule off in `web/eslint.config.js` with the reason beside it, never with a scattered `eslint-disable`.** The React Compiler rules of `eslint-plugin-react-hooks` (`refs`, `set-state-in-effect`, `preserve-manual-memoization`) are off because Weaver doesn't run the compiler; turn them on together with it. **Enforced** by `make test-web`, which runs the lint first and is CI's frontend job.
