# Feed Push Notifications Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Weaver installs on an iPhone's Home Screen and buzzes the phone once when an entry has waited on the user's Feed for a minute.

**Architecture:** Each wait is recorded where its state is stored (`loom_sessions.wait_since` / `wait_notified_at`, `assistant_conversations.attention_notified_at`); a worker task every 15 s claims the waits that are a minute old in one `UPDATE … RETURNING` and sends them, and chat approvals (which live only in the API's memory) are timed by the API. Sending is standard Web Push: one VAPID key pair per instance, one `push_subscriptions` row per device, a sender that posts only to known push hosts. The web app gains a manifest, icons, a service worker that only shows notifications, safe-area insets, and a "This device" section in Preferences → Notifications.

**Tech Stack:** Go 1.25 (chi, zerolog, `github.com/SherClockHolmes/webpush-go` v1.4.0), Postgres, React + Vite + Tailwind 4, Vitest, Playwright, nginx.

**Spec:** [`docs/superpowers/specs/2026-12-16-feed-push-notifications-design.md`](../specs/2026-12-16-feed-push-notifications-design.md). Read it with the task: this plan argues from it and does not repeat its reasons.

## Global Constraints

- Work only under this worktree. Stage and commit by path (`git add <paths>`, never `-A`, `.` or `commit -a`). Prefix every commit `[ADEVT-1568]`. **Never add a `Co-Authored-By` trailer** (the repo's commit hook is not installed in loom worktrees, so nothing stops it but you).
- Fixed values, from the spec: wait delay **60 s**; check every **15 s**; push TTL **12 h** (`43200`); urgency **high**; request timeout **10 s**; retry **twice** on 429/5xx; title cut **100** characters, body **200**, ending in `…`; at most **20** devices per user; one test per user per **10 s**.
- Push hosts, exactly: `push.apple.com` and subdomains, `fcm.googleapis.com`, `updates.push.services.mozilla.com`, `notify.windows.com` and subdomains; `https` only; the sender follows no redirect.
- Payload shape, exactly: `{"web_push": 8030, "notification": {"title", "body", "navigate", "tag"}}`.
- No new environment variable, container, NATS event, loom stream reader, or way for a session row to end. `mcp/` and `mcpb/` are untouched. All routes are additive.
- The service worker caches nothing and has no `fetch` handler.
- Every UI string is in `web/src/i18n/en.json` and translated (not copied) in the 8 other locale files; `i18n.test.ts` fails a non-English value equal to the English one. Server texts go in all 9 files under `api/internal/i18n/translations/`.
- A user-facing API error is `model.NewKeyedError(sentinel, "error_key", "english message", params)` and gets `errors.<key>` in all 9 web locale files.
- Go: wrap errors with context, `context.Context` first, zerolog through `log.Ctx(ctx)`, UTC times, interfaces declared by the consumer, constructor injection, UUIDv4 for the new rows.
- Run every new or changed SQL statement through `scripts/pg-scratch.sh` with `PREPARE` and a cast on each bare parameter inside a `CASE` before relying on it. The statements this plan gives in full were proven that way on 2026-12-16; prove them again if you change a character.
- A Go test helper that runs SQL is named `runSQL`. A local security hook refuses to write a file containing the word "exec" directly followed by an open parenthesis.
- `web/CLAUDE.md` and `api/CLAUDE.md` have no byte budget left: add no rule there.

## Decisions the spec left to the builder

- **Library:** `github.com/SherClockHolmes/webpush-go` v1.4.0. After `go get`, run `go doc github.com/SherClockHolmes/webpush-go` and use the names it prints; where one differs from this plan, the library's wins.
- **Key pair storage:** a one-row table `push_vapid_keys`, not `system_settings` (the admin settings endpoints return every row of that table).
- **Delete route:** `DELETE /api/v1/user/push/subscriptions?endpoint=<url-encoded>` (a query parameter; a `DELETE` body does not survive every proxy).
- **Icons:** rendered once from an SVG with `rsvg-convert`; the SVG and the PNGs are committed.
- **Service worker in E2E:** not run for real (the stack's origin is not a secure context). E2E stubs `navigator.serviceWorker`, `PushManager` and `Notification` in an init script; the worker file itself is unit-tested in Vitest.
- **Safe-area insets in E2E:** the insets are read through CSS variables (`--safe-top` …) that default to `env(safe-area-inset-*)`, so a spec sets them to an iPhone 15's values.
- **Sending concurrency:** sequential, bounded by the check's 60 s budget.
- **`LoomSessionState` gains `Since`** as a field, so `UpdateState` keeps its signature and its three test fakes compile unchanged.

## Corrections made while building

Found by the builders and reviewers on 2026-12-17, and applied in the task texts below.

- **The wait's start is not capped at now** (Task 11). The first statement capped it, so a loom `since` a little ahead of this host's clock was stored as an earlier `wait_since`, and the same wait stored again read as a new one: with loom unreachable for a minute in between, one wait buzzed twice. The spec's sentence "never in the future" is withdrawn with it.
- **The text cutter is `ellipsize`, not `cutRunes`** (Tasks 8, 12, 13, 14). Package `service` already has a `cutRunes` that cuts with no ellipsis; existing code keeps its name.
- **The migration has a migrate-seed-up-down test** (Task 5), `TestDB_FeedPushMigration_BackfillMarksWhatAlreadyWaits`, as `api/internal/database/CLAUDE.md` requires for a migration that rewrites rows.
- **The subscribe route ignores fields it does not use** (Task 9): a browser's `toJSON()` also sends `expirationTime`.
- **`webpush.Sender.Send` returns an error only when no HTTP answer was had** (Tasks 6, 8), always with `Result{Failed, 0}`; a send that is neither delivered nor gone is `push_send_failed` with `status` "0" when there was no answer.
- **`AssistantDeps.AfterFunc` returns nothing** (Task 14): no timer is ever stopped.
- **A modal's height limit leaves room for the insets** (Task 3), for every size and for top-placed modals.
- **Task 10 added a guide of its own**, `docs/claude/web-push-on-iphone.md`; Task 15's guide links it.
- **The migration is 000123, and `main` was merged three more times**: twice while building (two tasks added along the way, "13M" before Task 14 and "16M" before the last gates) and once at the hand-over, when the merge into `main` was asked for. `main` first took 000117 to 000120, then 000121, then 000122 (the Epic Runner's seed), so the pair was renamed inside each merge of `main` (`[ADEVT-1568] Merge main`): to 000121, to 000122, then to 000123, each time with the versions in its data test (now 122 before, 123 after) and the file name Task 13's backfill test reads. Task 1 below still tells the numbers as they stood that day.
- **Loom's `since` is `main`'s text** (the same merge). `main` gave `model.LoomSessionState` a `Since string` of its own and stores it as `loom_sessions.status_since`, so this branch's `*time.Time` field and its parsing in `applyState` went. `UpdateState` now binds `main`'s `$6` (the text) and `$7` (the sync time) and a new `$8`, the text parsed by `parseLoomSince` (RFC 3339 to UTC, NULL when blank or unparseable), and the wait rule reads `$7` and `$8` where Task 11's text below shows `$6` and `$7`. The rule is the same and was proven again against Postgres. Not taken: telling a new wait by comparing the stored `status_since` text, which would not depend on the two hosts' clocks; left as a follow-up.
- **The check reads only `feature_assistant_waiting`** (Task 13), as the spec says. The Feed's chat list also hides chats while the assistant is switched off, so a chat that asked in the minute before an admin switches it off still buzzes. Left as a known limit.
- **The whole-branch review ran before Task 16's gates**, in two halves (backend, web), followed by one wave of fixes, so that `make test`, `make test-db` and `make test-e2e` run once, on the tree that ships.
- **A tap on a link from another origin opens the Feed on the app's own origin** (the review's fix wave; the spec said such a link "is ignored"). A `BASE_URL` that is not the address the phone installed from would otherwise make every tap do nothing. No foreign origin is ever opened.
- **A test send that got no answer has its own error key, `push_send_unreachable`** (the same wave): "refused (0)" misled in the likeliest install mistake, a server with no outbound HTTPS. Every other failed test send stays `push_send_failed` with its status.
- **`BASE_URL` is trimmed of a trailing slash, and the VAPID subject is built from the parsed URL** (the same wave): `https://host/` gave tap links with `//`, and `HTTPS://host` gave a subject Apple refuses.

## Review Focus

Inputs the spec implies and a person will meet; each line names the test that pins it.

1. **A push service that hangs.** The check stops at its budget, reports what it dropped, and the next run works. → Task 12, `TestFeedPush_Check_StopsAtBudget`; Task 6, `TestSender_StopsWhenContextEnds`.
2. **The same phone signed in as someone else, on an account already at 20 devices.** The device just stored must not be the one pruned. → Task 7, `TestDB_PushSubscriptions_MovedDeviceSurvivesPrune`.
3. **An item title or an agent's question in emoji, CJK or Arabic at the cut.** Cut on characters, never inside one; the payload stays valid JSON. → Task 8, `TestEllipsize_NeverSplitsACharacter`.
4. **A push the service worker can't read, or one that links to another origin.** It shows the generic notification, and never opens a foreign origin. → Task 2, `sw.test.ts`.
5. **A subscription that is not what a browser sends** (keys of the wrong length, not base64, a 10 kB endpoint). Refused with 400 when stored, not a 500 at the first send. → Task 9, `TestPushHandler_Subscribe_BadKeysRefused`.

## Running commands on this machine

Anything that compiles or runs tests goes through loom's queue, **in the foreground**, on the pinned toolchain. The steps below give the bare command; wrap it:

```bash
loom job run -d "<what>" --mem 3 -- nix develop -c sh -c '<command>'
```

- Web commands need `cd web && npm ci` once first (the worktree has no `node_modules`). So does `make lint-docs`: the docs lint resolves `web/node_modules` as a path and fails with `path not found` without it.
- DB-backed Go tests (`TestDB_*`): `make test-db`.
- E2E, one spec (see `docs/claude/e2e-one-spec-docker.md` for the whole procedure and its traps): build and start `docker compose -f docker-compose.e2e.yml -p weaver-e2e-adevt1568`, run `--project=setup`, `--project=chromium-setup --no-deps`, then `--project=chromium --no-deps --workers=2 tests/<spec>`; submit it with `--lock weaver-e2e --mem 4`; finish with `down -v --rmi local --remove-orphans`.
- A script run through `loom job` starts with `#!/usr/bin/env bash` (there is no `/bin/bash`), and lives in `/tmp/adevt-1568/`, never in the worktree.

## File map

| File | Responsibility |
|---|---|
| `web/public/manifest.webmanifest`, `web/public/icons/*`, `web/public/sw.js` | The installable app and its notification-only worker |
| `web/src/pwa/sw.test.ts`, `web/src/pwa/manifest.test.ts` | Unit tests of the two static files |
| `web/src/utils/loginRedirect.ts` | Where a 401 sends the browser |
| `web/src/utils/push.ts` | Pure: section state, key conversion, "gone" detection |
| `web/src/utils/pushDevice.ts` | Browser side effects: register, subscribe, turn off, re-store |
| `web/src/api/push.ts`, `web/src/hooks/usePush.ts` | The four routes, and the public-key query |
| `web/src/components/preferences/PushDeviceSection.tsx` | The "This device" section |
| `api/internal/database/migrations/000123_feed_push.{up,down}.sql` | Tables, columns, backfills |
| `api/internal/model/push.go` | `PushSubscription`, `DueSessionWait`, `DueChatWait`, `PushChatTarget` |
| `api/internal/webpush/` | Endpoint rule, VAPID subject, payload, sender |
| `api/internal/repository/push.go` | Subscriptions and the key pair |
| `api/internal/repository/loom_session.go`, `assistant.go` | The wait rule, the two claims, the chat lookup |
| `api/internal/service/push.go` | `PushService`: keys, subscribe, test, `Notify` |
| `api/internal/service/push_feed.go`, `push_text.go` | `FeedPushService`: the check, approvals, the texts |
| `api/internal/handler/push.go` | The four routes |
| `docs/claude/feed-push-notifications.md` | The traps, for the next session |

---

### Task 1: Merge `main`

`main` already holds migration `000116_repository_loom_setups`; this branch ends at 000115.

**Files:** none of your own.

- [ ] **Step 1: Merge**

```bash
git merge --no-edit main
```

Expected: a merge commit, no conflict. Give the merge commit the message `[ADEVT-1568] Merge main` if git asks for one.

- [ ] **Step 2: Confirm the next migration number is 117**

Run: `ls api/internal/database/migrations | tail -2`
Expected: `000116_repository_loom_setups.down.sql` and `.up.sql`.

- [ ] **Step 3: Baseline**

Run: `cd api && go build ./... && go vet ./internal/service/... ./internal/repository/... ./internal/handler/...`
Expected: no output.

---

### Task 2: The installable app

**Files:**
- Create: `web/public/manifest.webmanifest`, `web/public/icons/icon.svg`, `web/public/icons/favicon.svg`, `web/public/icons/apple-touch-icon.png`, `web/public/icons/icon-192.png`, `web/public/icons/icon-512.png`, `web/public/icons/icon-maskable-512.png`, `web/public/sw.js`
- Create: `web/src/pwa/sw.test.ts`, `web/src/pwa/manifest.test.ts`, `web/src/utils/pushDevice.ts`
- Create: `test/e2e/tests/pwa/pwa-assets.spec.ts`
- Modify: `web/index.html`, `web/src/main.tsx`, `web/src/contexts/ThemeContext.tsx`, `docker/nginx.conf`

**Interfaces:**
- Produces: `registerServiceWorker(): void` in `web/src/utils/pushDevice.ts` (Task 10 adds the rest of that file). The worker shows a notification with `data.navigate`; its icon is `/icons/icon-192.png`. The generic notification is title `Weaver`, body `Something is waiting on your Feed.`, link `/user/feed`.

- [ ] **Step 1: Write the failing worker tests** in `web/src/pwa/sw.test.ts`

Load the worker as text the way `web/src/utils/agentIcons.test.ts` loads a Go file (`import.meta.glob<string>('../../public/sw.js', { eager: true, query: '?raw', import: 'default' })`), build a fake `self` (`addEventListener` collecting handlers by name, `skipWaiting`, `clients.claim/matchAll/openWindow`, `registration.showNotification`, `location.origin = 'https://weaver.example'`), and evaluate the source against it with the `Function` constructor. Each event is `{ waitUntil(p) { pending.push(p) } , … }`; a test awaits `Promise.all(pending)`.

```ts
it('reads the worker file', () => expect(source).toContain('notificationclick'))
it('has no fetch handler', () => expect(Object.keys(handlers)).not.toContain('fetch'))
it('takes over at once', async () => {
  // install → self.skipWaiting() called; activate → waitUntil(self.clients.claim())
})
it('shows the notification a declarative payload describes', async () => {
  await push({ web_push: 8030, notification: { title: 'ADEVT-1 A', body: 'Which way?', navigate: 'https://weaver.example/d/projects/ADEVT/items/1?tab=agent', tag: 'session:x:1' } })
  expect(shown).toEqual([['ADEVT-1 A', expect.objectContaining({ body: 'Which way?', tag: 'session:x:1', icon: '/icons/icon-192.png', data: { navigate: 'https://weaver.example/d/projects/ADEVT/items/1?tab=agent' } })]])
})
it.each([
  ['no data', undefined],
  ['not JSON', { json() { throw new Error('bad') } }],
  ['no title', { json: () => ({ notification: { body: 'x' } }) }],
])('shows the generic notification when the payload has %s', async (_n, data) => {
  // shown[0] is ['Weaver', objectContaining({ body: 'Something is waiting on your Feed.', data: { navigate: '/user/feed' } })]
})
it('focuses an open window and sends it to the link', async () => {
  // matchAll resolves [client]; expect notification.close, client.navigate(url), client.focus called; openWindow not called
})
it('opens a window when none is open', async () => { /* openWindow called with the link */ })
it('opens a window when the open one cannot navigate', async () => { /* client.navigate rejects → openWindow(url) */ })
it('ignores a link to another origin', async () => {
  // data.navigate 'https://evil.example/x' → notification.close called; navigate, focus and openWindow never called
})
it('resolves a relative link against its own origin', async () => { /* '/user/feed' → 'https://weaver.example/user/feed' */ })
```

- [ ] **Step 2: Write the failing manifest test** in `web/src/pwa/manifest.test.ts`

Load `../../public/manifest.webmanifest` the same way and `JSON.parse` it.

```ts
expect(m).toMatchObject({ name: 'Weaver', short_name: 'Weaver', id: '/', start_url: '/', scope: '/', display: 'standalone', background_color: '#f9fafb', theme_color: '#ffffff' })
expect(m.icons).toEqual([
  { src: '/icons/icon-192.png', sizes: '192x192', type: 'image/png', purpose: 'any' },
  { src: '/icons/icon-512.png', sizes: '512x512', type: 'image/png', purpose: 'any' },
  { src: '/icons/icon-maskable-512.png', sizes: '512x512', type: 'image/png', purpose: 'maskable' },
])
```

- [ ] **Step 3: Run both; they fail**

Run: `cd web && npx vitest run src/pwa`
Expected: FAIL, the glob matches nothing (`source` is empty).

- [ ] **Step 4: Write `web/public/sw.js` and `web/public/manifest.webmanifest`**

Plain JavaScript, no imports, no build step. Listeners: `install` (`self.skipWaiting()`), `activate` (`event.waitUntil(self.clients.claim())`), `push`, `notificationclick`. The `push` handler reads `event.data.json().notification` inside a `try`, falls back to the generic notification when there is no data, the read throws or `title` is not a non-empty string, and always calls `event.waitUntil(self.registration.showNotification(title, { body, tag, icon: '/icons/icon-192.png', data: { navigate } }))`. The click handler closes the notification, resolves `data.navigate` with `new URL(link, self.location.origin)`, returns if its origin differs, then `clients.matchAll({ type: 'window', includeUncontrolled: true })`: with a client, `await client.navigate(url)` then `client.focus()`, falling back to `clients.openWindow(url)` if `navigate` is missing or rejects; with none, `clients.openWindow(url)`.

- [ ] **Step 5: Draw the icons**

`web/public/icons/icon.svg` (the source; square, opaque, the W inside the maskable safe zone):

```svg
<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512">
  <rect width="512" height="512" fill="#4f39f6"/>
  <path d="M136 168 L196 344 L256 216 L316 344 L376 168" fill="none" stroke="#fff" stroke-width="44" stroke-linecap="round" stroke-linejoin="round"/>
</svg>
```

`favicon.svg` is the same with `rx="96"` on the `rect`. Render the PNGs (not a loom job: it compiles nothing):

```bash
cd web/public/icons && for s in "180 apple-touch-icon" "192 icon-192" "512 icon-512" "512 icon-maskable-512"; do set -- $s; nix shell nixpkgs#librsvg -c rsvg-convert -w $1 -h $1 icon.svg -o $2.png; done
file *.png
```

Expected: four `PNG image data` lines with sizes 180, 192, 512, 512.

- [ ] **Step 6: Link them in `web/index.html`, and register the worker**

In `<head>`: the viewport becomes `width=device-width, initial-scale=1.0, viewport-fit=cover`; add `<link rel="manifest" href="/manifest.webmanifest" />`, `<link rel="icon" type="image/svg+xml" href="/icons/favicon.svg" />`, `<link rel="apple-touch-icon" href="/icons/apple-touch-icon.png" />`, `<meta name="theme-color" content="#ffffff" />`. Add **no** `apple-mobile-web-app-status-bar-style` meta.

`registerServiceWorker()` in `web/src/utils/pushDevice.ts` registers `/sw.js` when `navigator.serviceWorker` exists and swallows a rejection; `web/src/main.tsx` calls it once before rendering.

`ThemeContext.tsx`: where it applies the theme to the document, set the `theme-color` meta to `#ffffff` in light and `#101828` in dark (the top bar's two backgrounds).

- [ ] **Step 7: Run the unit tests, lint and typecheck**

Run: `cd web && npx vitest run src/pwa && npm run lint && npm run typecheck`
Expected: PASS, no lint or type error. If eslint reports `public/sw.js`, add a config block for that file with `globals.serviceworker` rather than ignoring the file.

- [ ] **Step 8: nginx**

In `docker/nginx.conf`, before the regex location with the one-year rule:

```nginx
location = /sw.js {
    add_header Cache-Control "no-cache";
    # + the server block's security headers, copied exactly as written above
}
location = /manifest.webmanifest {
    types { }
    default_type application/manifest+json;
    add_header Cache-Control "no-cache";
    # + the same security headers
}
location ^~ /icons/ {
    expires 1d;
    # + the same security headers
}
```

- [ ] **Step 9: E2E** in `test/e2e/tests/pwa/pwa-assets.spec.ts`

```ts
const IN_DOCKER_STACK = !!process.env.BASE_URL && !process.env.BASE_URL.includes('localhost')

test('the page links the manifest and covers the screen', async ({ page }) => {
  await page.goto('/login')
  await expect(page.locator('link[rel="manifest"]')).toHaveAttribute('href', '/manifest.webmanifest')
  await expect(page.locator('link[rel="apple-touch-icon"]')).toHaveAttribute('href', '/icons/apple-touch-icon.png')
  await expect(page.locator('meta[name="viewport"]')).toHaveAttribute('content', /viewport-fit=cover/)
  await expect(page.locator('meta[name="apple-mobile-web-app-status-bar-style"]')).toHaveCount(0)
})

test('the manifest and every icon it names are served', async ({ request }) => {
  // GET /manifest.webmanifest → 200, display 'standalone'; each icons[].src → 200 with content-type image/png
})

test('nginx serves the worker, manifest and icons with their own cache rules', async ({ request }) => {
  test.skip(!IN_DOCKER_STACK, 'the cache headers are nginx\'s, which only the Docker stack runs')
  // /sw.js: cache-control 'no-cache', x-content-type-options 'nosniff', content-type /javascript/
  // /manifest.webmanifest: cache-control 'no-cache', content-type /^application\/manifest\+json/, x-content-type-options 'nosniff'
  // /icons/apple-touch-icon.png: cache-control contains 'max-age=86400', x-content-type-options 'nosniff'
  // /icons/icon-192.png: cache-control does NOT contain 'immutable'
})
```

Run it in the Docker stack (see "Running commands"). Expected: 3 passed.

- [ ] **Step 10: Commit**

```bash
git add web/public web/src/pwa web/src/utils/pushDevice.ts web/index.html web/src/main.tsx web/src/contexts/ThemeContext.tsx docker/nginx.conf test/e2e/tests/pwa/pwa-assets.spec.ts
git commit -m "[ADEVT-1568] Weaver installs on a Home Screen: manifest, icons and a notification-only service worker"
```

---

### Task 3: Safe areas

**Files:**
- Modify: `web/src/index.css` (`:root`), `web/src/components/AppShell.tsx:183`, `web/src/components/PoweredByFooter.tsx:5`, `web/src/contexts/LayoutContext.tsx` (`containerClass`), `web/src/components/ui/dockFrame.ts:8`, `web/src/components/AppSidebar.tsx:321-325`, `web/src/components/dock/ScreenPanel.tsx:101`, `web/src/contexts/NotificationContext.tsx:38`, `web/src/components/ui/Modal.tsx:62-63`
- Test: `test/e2e/tests/pwa/safe-area.spec.ts`

**Interfaces:**
- Produces: CSS variables `--safe-top`, `--safe-right`, `--safe-bottom`, `--safe-left` on `:root`, each `env(safe-area-inset-<side>, 0px)`. Every inset in the app is read through them, never through `env()` directly.

- [ ] **Step 1: Write the failing spec** `test/e2e/tests/pwa/safe-area.spec.ts`

Use the phone viewport and the menu-opening steps of `test/e2e/tests/navigation/phone-layout.spec.ts`. `insets(page, css)` is `page.addStyleTag({ content: ':root{' + css + '}' })`.

```ts
test('in a browser tab nothing moves', async ({ page }) => {
  // top bar (the <nav>) height is 57 (3.5rem + 1px), its box starts at y 0
})
test('the top bar clears the island and the footer clears the home indicator', async ({ page }) => {
  await insets(page, '--safe-top:59px;--safe-bottom:34px')
  // nav height 116 (±1); every button and link inside nav has y >= 59
  // after scrolling to the bottom: the footer's text bottom <= viewport height - 34
  // a sticky page header (sticky-page-header) sits at y >= 116 after scrolling
})
test('the phone menu opens below the bar and stops above the home indicator', async ({ page }) => {
  await insets(page, '--safe-top:59px;--safe-bottom:34px')
  // menu panel y >= 116; panel bottom <= viewport height - 34
})
test('landscape keeps controls clear of the island at the side', async ({ page }) => {
  await insets(page, '--safe-left:59px;--safe-right:59px')
  // first control in nav: x >= 59; last control: right edge <= viewport width - 59
})
test('a modal clears the bottom inset', async ({ page }) => {
  await insets(page, '--safe-bottom:34px')
  // open any modal on the page: its panel bottom <= viewport height - 34
})
```

- [ ] **Step 2: Run it in the Docker stack; all but the first test fail**

- [ ] **Step 3: Implement**

- `index.css` `:root`: add the four `--safe-*` variables; `--app-header-h: calc(3.5rem + 1px + var(--safe-top))`; `--app-footer-h: calc(2.5rem + var(--safe-bottom))`. `--app-fill-h` already derives from both.
- `AppShell.tsx:183` (`<nav>`): add `pt-(--safe-top)`; the inner `h-14` row stays.
- `PoweredByFooter.tsx`: add `pb-(--safe-bottom)`.
- `LayoutContext.containerClass`: replace each `px-N` step with the pair `pl-[max(<N>,var(--safe-left))] pr-[max(<N>,var(--safe-right))]` (`1rem`, `sm:` `1.5rem`, `lg:` `2rem`).
- `dockFrame.ts:8`: `top-14` → `top-(--app-header-h)`; add `pb-(--safe-bottom)`.
- `AppSidebar.tsx:325`: `top-14` → `top-(--app-header-h)`; `max-h-[calc(100dvh-4.5rem)]` → `max-h-[calc(100dvh-var(--app-header-h)-1rem-var(--safe-bottom))]`.
- `ScreenPanel.tsx:101`: add `pb-(--safe-bottom)`.
- `NotificationContext.tsx:38`: `bottom-4 right-4` → `bottom-[calc(1rem+var(--safe-bottom))] right-[calc(1rem+var(--safe-right))]`.
- `Modal.tsx:62`: the flex container gets `pt-(--safe-top) pb-(--safe-bottom)`.
- Sweep: `grep -rnE "(^|[\"' \`:])fixed([\"' \`]|$)" web/src` and `grep -rn "top-14\|h-14" web/src`; any other element pinned to the window's top or bottom edge that holds a control gets the same treatment. The JS-positioned popovers (`LabelPicker`, `Tooltip`, `UserSearchInput`, …) position against their anchor and stay as they are.

- [ ] **Step 4: Run the spec, then the three layout specs the change can break**

Run in the Docker stack: `tests/pwa/safe-area.spec.ts tests/navigation/phone-layout.spec.ts`, plus the sticky-chrome and scroll-fit specs (`grep -rl "sticky\|scroll-fit\|app-fill" test/e2e/tests` names them).
Expected: all pass.

- [ ] **Step 5: Commit**

```bash
git add web/src/index.css web/src/components web/src/contexts test/e2e/tests/pwa/safe-area.spec.ts
git commit -m "[ADEVT-1568] The app keeps clear of the Dynamic Island and the home indicator"
```

---

### Task 4: An expired sign-in returns to the page

**Files:**
- Create: `web/src/utils/loginRedirect.ts`, `web/src/utils/loginRedirect.test.ts`, `test/e2e/tests/auth/login-expired-redirect.spec.ts`
- Modify: `web/src/api/client.ts` (the 401 branch of the response interceptor)

**Interfaces:**
- Consumes: `isSafeRedirectPath(next: string): boolean` from `web/src/utils/safeRedirect.ts`.
- Produces: `loginUrlFor(loc: { pathname: string; search: string; hash: string }): string`.

- [ ] **Step 1: Write the failing unit test**

```ts
it.each([
  [{ pathname: '/user/feed', search: '', hash: '' }, '/login?next=%2Fuser%2Ffeed'],
  [{ pathname: '/d/projects/ADEVT/items/1568', search: '?tab=agent', hash: '' }, '/login?next=%2Fd%2Fprojects%2FADEVT%2Fitems%2F1568%3Ftab%3Dagent'],
  [{ pathname: '/x', search: '?a=1', hash: '#h' }, '/login?next=%2Fx%3Fa%3D1%23h'],
  [{ pathname: '/', search: '', hash: '' }, '/login'],
  [{ pathname: '/login', search: '?next=%2Fuser%2Ffeed', hash: '' }, '/login?next=%2Fuser%2Ffeed'], // already there: keep what it has
  [{ pathname: '//evil.example', search: '', hash: '' }, '/login'],
  [{ pathname: '/a\\b', search: '', hash: '' }, '/login'],
])('%o → %s', (loc, want) => expect(loginUrlFor(loc)).toBe(want))
```

- [ ] **Step 2: Run it; it fails** — `cd web && npx vitest run src/utils/loginRedirect.test.ts` → "Cannot find module".

- [ ] **Step 3: Implement `loginUrlFor`**, and in `client.ts` replace `window.location.href = '/login'` with `window.location.href = loginUrlFor(window.location)`. The module imports nothing from `api/` (the client imports it).

- [ ] **Step 4: Run it; it passes.** Then `npm run lint && npm run typecheck`.

- [ ] **Step 5: E2E** `test/e2e/tests/auth/login-expired-redirect.spec.ts`, modelled on `tests/auth/login-redirect.spec.ts`

```ts
test('an expired sign-in on a deep link ends on that link after signing in', async ({ page, testUser }) => {
  // a signed-out page, got the way login-redirect.spec.ts gets its own
  await page.goto('/login')
  await page.evaluate(() => localStorage.setItem('weaver_token', 'expired.token.value'))
  await page.goto('/user/feed')
  await expect(page).toHaveURL(/\/login\?next=%2Fuser%2Ffeed$/)
  // sign in with testUser's email and password as login-redirect.spec.ts does
  await expect(page).toHaveURL(/\/user\/feed$/)
})
```

Run it in the Docker stack. Expected: 1 passed.

- [ ] **Step 6: Commit**

```bash
git add web/src/utils/loginRedirect.ts web/src/utils/loginRedirect.test.ts web/src/api/client.ts test/e2e/tests/auth/login-expired-redirect.spec.ts
git commit -m "[ADEVT-1568] An expired sign-in returns to the page it was on"
```

---

### Task 5: The migration and the models

**Files:**
- Create: `api/internal/database/migrations/000123_feed_push.up.sql`, `.down.sql` (through `make migrate-new name=feed_push`)
- Create: `api/internal/model/push.go`
- Modify: `api/internal/model/errors.go`, `api/internal/model/loom_session.go:239-244`

**Interfaces:**
- Produces, in package `model`:

```go
type PushSubscription struct { // no JSON tags: it holds the device's keys
	ID            uuid.UUID
	UserID        uuid.UUID
	Endpoint      string
	P256dh        string
	Auth          string
	UserAgent     string
	CreatedAt     time.Time
	LastSuccessAt *time.Time
}

// DueSessionWait is one session wait the check claimed.
type DueSessionWait struct {
	SessionID  uuid.UUID
	UserID     uuid.UUID // the item's assignee
	Namespace  string    // slug
	ProjectKey string
	ItemNumber int
	ItemTitle  string
	Group      string // needs_you or your_turn
	WaitReason string // "" when loom gave none
	WaitSince  time.Time
}

// DueChatWait is one chat verdict the check claimed.
type DueChatWait struct {
	ConversationID uuid.UUID
	UserID         uuid.UUID // the chat's owner
	Namespace      string
	ProjectKey     string
	ItemNumber     int
	ItemTitle      string
	AgentKey       string
	AgentName      string
	Gist           string
	AttentionAt    time.Time
}

// PushChatTarget is who an item chat's approval notification goes to, and where it links.
type PushChatTarget struct {
	UserID     uuid.UUID
	Namespace  string
	ProjectKey string
	ItemNumber int
	ItemTitle  string
	AgentKey   string
	AgentName  string
}

var ErrTooManyRequests = errors.New("too many requests") // errors.go
```

`LoomSessionState` gains `Since *time.Time` ("when loom last changed the session's status; nil when loom sent none or it does not parse").

- [ ] **Step 1: Create the pair** — `make migrate-new name=feed_push`. Expected: `000123_feed_push.up.sql` and `.down.sql`.

- [ ] **Step 2: Write the up migration**

```sql
CREATE TABLE push_subscriptions (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    endpoint        TEXT NOT NULL UNIQUE,
    p256dh          TEXT NOT NULL,
    auth            TEXT NOT NULL,
    user_agent      TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_success_at TIMESTAMPTZ
);
CREATE INDEX idx_push_subscriptions_user ON push_subscriptions(user_id, updated_at);

-- One row, ever: the instance's VAPID key pair. The private key is encrypted.
CREATE TABLE push_vapid_keys (
    singleton   BOOLEAN PRIMARY KEY DEFAULT true CHECK (singleton),
    public_key  TEXT NOT NULL,
    private_key TEXT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

ALTER TABLE loom_sessions ADD COLUMN wait_since TIMESTAMPTZ, ADD COLUMN wait_notified_at TIMESTAMPTZ;
-- Nothing already waiting buzzes on deploy.
UPDATE loom_sessions SET wait_since = now(), wait_notified_at = now()
 WHERE ended_at IS NULL AND (session_group = 'needs_you' OR (session_group = 'your_turn' AND verdict = 'done'));
CREATE INDEX idx_loom_sessions_wait_due ON loom_sessions (wait_since)
 WHERE wait_since IS NOT NULL AND wait_notified_at IS NULL;

ALTER TABLE assistant_conversations ADD COLUMN attention_notified_at TIMESTAMPTZ;
UPDATE assistant_conversations SET attention_notified_at = now() WHERE attention_verdict IS NOT NULL;
```

The down migration drops the index, the three columns and the two tables, each with `IF EXISTS`.

- [ ] **Step 3: Prove it applies**

Write `/tmp/adevt-1568/migrated.sql` selecting each new column and table with `LIMIT 0`, then run `scripts/pg-scratch.sh /tmp/adevt-1568/migrated.sql` (it applies every migration first).
Expected: `exit 0`.

- [ ] **Step 4: Write `model/push.go`, the sentinel and the `Since` field; build**

Run: `cd api && go build ./... && go test ./internal/model/... ./internal/database/...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/database/migrations/000123_feed_push.up.sql api/internal/database/migrations/000123_feed_push.down.sql api/internal/model/push.go api/internal/model/errors.go api/internal/model/loom_session.go
git commit -m "[ADEVT-1568] Tables and columns for devices, the server's key pair and waits"
```

---

### Task 6: The sender (`api/internal/webpush`)

**Files:**
- Create: `api/internal/webpush/endpoint.go`, `payload.go`, `sender.go`, `endpoint_test.go`, `payload_test.go`, `sender_test.go`
- Modify: `api/go.mod`, `api/go.sum`

**Interfaces:**
- Produces:

```go
var DefaultHosts = []string{"push.apple.com", ".push.apple.com", "fcm.googleapis.com",
	"updates.push.services.mozilla.com", "notify.windows.com", ".notify.windows.com"}

var ErrEndpointNotAllowed = errors.New("push endpoint not allowed")

// EndpointAllowed: an https URL with no user info whose host is in hosts. An
// entry with a leading dot matches subdomains; an entry with a port
// ("127.0.0.1:41234") matches that host and port only; any other entry
// matches only the default port.
func EndpointAllowed(endpoint string, hosts []string) bool

// Subject is the VAPID "sub": baseURL when it is https, else https:// + its host.
func Subject(baseURL string) string

type Notification struct{ Title, Body, Navigate, Tag string }
func Payload(n Notification) ([]byte, error) // the declarative JSON

type Subscription struct{ Endpoint, P256dh, Auth string }
type Keys struct{ Public, Private string } // base64url, as the library gives them
func GenerateKeys() (Keys, error)

type Outcome int
const (
	Delivered Outcome = iota + 1 // 2xx
	Gone                         // 404 or 410: the subscription no longer exists
	Failed                       // anything else, after any retries
)
type Result struct {
	Outcome Outcome
	Status  int // the push service's last status; 0 when no answer came
}

type Config struct {
	Hosts      []string          // nil: DefaultHosts
	Subject    string
	Transport  http.RoundTripper // nil: http.DefaultTransport
	RetryPause time.Duration     // 0: 500ms
}
func NewSender(cfg Config) *Sender
// Send refuses an endpoint outside Hosts with ErrEndpointNotAllowed and no request.
func (s *Sender) Send(ctx context.Context, sub Subscription, keys Keys, payload []byte) (Result, error)
```

- [ ] **Step 1: Add the library** — `cd api && go get github.com/SherClockHolmes/webpush-go@v1.4.0 && go doc github.com/SherClockHolmes/webpush-go | head -60`. It adds no other new module (`golang-jwt/jwt/v5` and `x/crypto` are already required); if `go.sum` gains one, stop and report it.

- [ ] **Step 2: Write the failing tests**

`endpoint_test.go`, `TestEndpointAllowed` over `DefaultHosts`:

```go
{"https://web.push.apple.com/QGf3", true}, {"https://push.apple.com/x", true},
{"https://WEB.PUSH.APPLE.COM/x", true}, {"https://fcm.googleapis.com/fcm/send/x", true},
{"https://updates.push.services.mozilla.com/wpush/v2/x", true},
{"https://wns2-par02p.notify.windows.com/w/?token=x", true},
{"https://web.push.apple.com:443/x", true},
{"http://web.push.apple.com/x", false}, {"https://push.apple.com.evil.example/x", false},
{"https://evilpush.apple.com/x", false}, {"https://user@web.push.apple.com/x", false},
{"https://web.push.apple.com:8443/x", false}, {"https://127.0.0.1/x", false},
{"https://localhost/x", false}, {"https://169.254.169.254/latest", false},
{"https://web.push.apple.com./x", false}, {"", false}, {"not a url", false},
```

and `TestEndpointAllowed_PortEntry`: hosts `{"127.0.0.1:41234"}` allows `https://127.0.0.1:41234/p`, refuses `https://127.0.0.1:41235/p` and `https://127.0.0.1/p`.

`TestSubject`: `https://weaver.example.com/` → `https://weaver.example.com`; `http://localhost:5173` → `https://localhost:5173`; `""` → `https://localhost`.

`payload_test.go`, `TestPayload_DeclarativeShape`: `Payload({"T","B","https://w/x","t"})` decodes equal to `{"web_push":8030,"notification":{"title":"T","body":"B","navigate":"https://w/x","tag":"t"}}`.

`sender_test.go`, against `httptest.NewTLSServer` with `Config{Hosts: []string{srv.Listener.Addr().String()}, Subject: "https://weaver.example.com", Transport: srv.Client().Transport, RetryPause: time.Millisecond}`. The device's keys are a fresh `ecdh.P256()` key (`p256dh` = its public key bytes, base64url without padding) and 16 random bytes (`auth`).

```go
func TestSender_DeliversEncryptedWithVAPID(t *testing.T)
// the receiver saw one POST with Content-Encoding "aes128gcm", TTL "43200", Urgency "high";
// Authorization starts "vapid t=" and carries "k=" + keys.Public; the JWT's payload has
// sub "https://weaver.example.com" (no "mailto:"), aud = the receiver's origin, exp within 24h;
// decrypt(body) == payload; the result is {Delivered, 201}.
func TestSender_GoneOn404And410(t *testing.T)          // {Gone, 404}, {Gone, 410}; one request each
func TestSender_RetriesOn5xxAnd429(t *testing.T)       // 503,503,201 → {Delivered,201}, 3 requests; 503×3 → {Failed,503}, 3 requests; 429×3 → {Failed,429}
func TestSender_NoRetryOnOtherStatus(t *testing.T)     // 403 → {Failed,403}, 1 request
func TestSender_RefusesUnlistedHost(t *testing.T)      // Hosts DefaultHosts, endpoint = the receiver → ErrEndpointNotAllowed, 0 requests
func TestSender_FollowsNoRedirect(t *testing.T)        // 307 to a second server → {Failed,307}; the second server saw 0 requests
func TestSender_StopsWhenContextEnds(t *testing.T)     // the receiver blocks; ctx with 50ms → returns within 1s with a wrapped error and {Failed,0}
func TestGenerateKeys(t *testing.T)                    // Public decodes (base64url) to 65 bytes, Private to 32
```

The decryption helper the first test needs (RFC 8291 over one RFC 8188 record):

```go
func decrypt(t *testing.T, body []byte, ua *ecdh.PrivateKey, auth []byte) []byte {
	t.Helper()
	salt, idLen := body[:16], int(body[20])
	asPub := body[21 : 21+idLen]
	pub, err := ecdh.P256().NewPublicKey(asPub)
	must(t, err)
	shared, err := ua.ECDH(pub)
	must(t, err)
	info := append(append([]byte("WebPush: info\x00"), ua.PublicKey().Bytes()...), asPub...)
	ikm := expand(t, shared, auth, info, 32)
	cek := expand(t, ikm, salt, []byte("Content-Encoding: aes128gcm\x00"), 16)
	nonce := expand(t, ikm, salt, []byte("Content-Encoding: nonce\x00"), 12)
	block, err := aes.NewCipher(cek)
	must(t, err)
	gcm, err := cipher.NewGCM(block)
	must(t, err)
	plain, err := gcm.Open(nil, nonce, body[21+idLen:], nil)
	must(t, err)
	plain = bytes.TrimRight(plain, "\x00")
	return plain[:len(plain)-1] // the 0x02 that ends the last record
}

// expand is HKDF-SHA256: extract with salt, expand with info, n bytes.
func expand(t *testing.T, secret, salt, info []byte, n int) []byte {
	t.Helper()
	out := make([]byte, n)
	_, err := io.ReadFull(hkdf.New(sha256.New, secret, salt, info), out)
	must(t, err)
	return out
}
```

- [ ] **Step 3: Run them; they fail** — `cd api && go test ./internal/webpush/...` → build errors for the undefined names.

- [ ] **Step 4: Implement**

`Send` checks `EndpointAllowed` first, then calls the library's `SendNotificationWithContext` with `Options{HTTPClient, Subscriber: cfg.Subject, TTL: 43200, Urgency: webpush.UrgencyHigh, VAPIDPublicKey, VAPIDPrivateKey}`, closes the response body, and classifies the status. The sender owns one `http.Client{Timeout: 10 * time.Second, Transport: cfg.Transport, CheckRedirect: func(...) error { return http.ErrUseLastResponse }}`. A transport error is retried like a 5xx; waiting between attempts selects on `ctx.Done()`. If the `sub` test shows the library prefixing `mailto:` to an `https:` subject, report it instead of working around it.

- [ ] **Step 5: Run them; they pass** — `cd api && go test ./internal/webpush/... -race -cover`. Expected: PASS, coverage ≥ 80%.

- [ ] **Step 6: Commit**

```bash
git add api/go.mod api/go.sum api/internal/webpush
git commit -m "[ADEVT-1568] A Web Push sender that posts only to known push services"
```

---

### Task 7: Devices and the key pair in the database

**Files:**
- Create: `api/internal/repository/push.go`, `push_test.go`, `push_db_test.go`

**Interfaces:**
- Consumes: `model.PushSubscription`; the tables of Task 5; `dbtest.Migrated(t)` and `seedLabelWorld(t, db)` (`api/internal/repository/label_db_test.go`).
- Produces: `NewPushRepository(db *sql.DB) *PushRepository` with

```go
// UpsertSubscription stores sub by endpoint: the same endpoint again takes the
// new keys, user agent and owner, and updated_at = now(). It fills sub.ID and sub.CreatedAt.
func (r *PushRepository) UpsertSubscription(ctx context.Context, sub *model.PushSubscription) error
// PruneSubscriptions keeps the user's `keep` most recently stored rows (updated_at DESC, id DESC).
func (r *PushRepository) PruneSubscriptions(ctx context.Context, userID uuid.UUID, keep int) error
func (r *PushRepository) GetSubscription(ctx context.Context, userID uuid.UUID, endpoint string) (*model.PushSubscription, error) // model.ErrNotFound
func (r *PushRepository) ListSubscriptions(ctx context.Context, userID uuid.UUID) ([]model.PushSubscription, error)               // ORDER BY created_at, id
func (r *PushRepository) DeleteSubscription(ctx context.Context, userID uuid.UUID, endpoint string) error                         // nil when there is none
func (r *PushRepository) DeleteSubscriptionByID(ctx context.Context, id uuid.UUID) error
func (r *PushRepository) MarkSubscriptionSuccess(ctx context.Context, id uuid.UUID, at time.Time) error
// EnsureKeys stores the pair unless one exists, then returns the stored pair.
func (r *PushRepository) EnsureKeys(ctx context.Context, publicKey, privateKeyEnc string) (string, string, error)
func (r *PushRepository) GetKeys(ctx context.Context) (publicKey, privateKeyEnc string, err error) // model.ErrNotFound
```

- [ ] **Step 1: Write the failing tests**

`push_test.go` pins the query constants' text (the pattern of `assistant_run_test.go`):

```go
func TestPushQueries(t *testing.T)
// upsertPushSubscriptionQuery contains "ON CONFLICT (endpoint) DO UPDATE SET user_id = EXCLUDED.user_id" and "updated_at = now()"
// prunePushSubscriptionsQuery contains "ORDER BY updated_at DESC, id DESC LIMIT $2"
// ensurePushKeysQuery contains "ON CONFLICT (singleton) DO NOTHING"
// deletePushSubscriptionQuery contains "user_id = $1 AND endpoint = $2"
```

`push_db_test.go` (each starts with `db := dbtest.Migrated(t)`; a second user is inserted with `runSQL`):

```go
func TestDB_PushSubscriptions_UpsertMovesDevice(t *testing.T)
// A stores endpoint E; B stores E with other keys → one row, owned by B, with B's keys; GetSubscription(A, E) is ErrNotFound
func TestDB_PushSubscriptions_MovedDeviceSurvivesPrune(t *testing.T)
// A stored E long ago (set its created_at and updated_at a day back with runSQL); B holds 20 rows; B stores E; Prune(B, 20)
// → B holds 20 rows, E among them; the one gone is B's least recently stored
func TestDB_PushSubscriptions_DeleteIsPerUser(t *testing.T) // Delete(A, B's endpoint) removes nothing and returns nil
func TestDB_PushSubscriptions_GoWithTheirUser(t *testing.T) // deleting the user row deletes its subscriptions
func TestDB_PushSubscriptions_MarkSuccess(t *testing.T)     // LastSuccessAt is nil, then the time given (UTC)
func TestDB_PushKeys_FirstPairWins(t *testing.T)
// GetKeys → ErrNotFound; EnsureKeys("pub1","enc1") → ("pub1","enc1"); EnsureKeys("pub2","enc2") → ("pub1","enc1")
```

- [ ] **Step 2: Run them; they fail** — `cd api && go test ./internal/repository/ -run 'TestPushQueries'` → undefined names.

- [ ] **Step 3: Implement `push.go`.** Prove the upsert, the prune and the key insert through `scripts/pg-scratch.sh` with `PREPARE` first.

- [ ] **Step 4: Run them; they pass** — `cd api && go test ./internal/repository/ -run 'TestPushQueries' -race`, then `make test-db`. Expected: PASS, the six `TestDB_Push*` among them.

- [ ] **Step 5: Commit**

```bash
git add api/internal/repository/push.go api/internal/repository/push_test.go api/internal/repository/push_db_test.go
git commit -m "[ADEVT-1568] Devices and the server's key pair in the database"
```

---

### Task 8: `PushService`

**Files:**
- Create: `api/internal/service/push.go`, `push_text.go`, `push_test.go`, `push_text_test.go`
- Modify: `api/internal/i18n/translations/{ar,de,en,es,fr,ja,ko,pt,zh}.json`, `api/internal/i18n/i18n_test.go`, `api/internal/weburl/weburl.go`, `weburl_test.go`

**Interfaces:**
- Consumes: Task 6's `webpush` names; Task 7's repository methods; `crypto.Encryptor`'s `Encrypt(string) (string, error)` and `Decrypt(string) (string, error)`; `i18n.T(lang, key string, args ...string) string`; the user setting `language` (as `getUserLanguage` in `api/internal/workers/email_template.go` reads it) and the system setting `brand_name` (as `NamespaceService.getBrandName`, `api/internal/service/namespace.go:956`).
- Produces:

```go
const (
	PushWaitDelay     = 60 * time.Second
	PushCheckInterval = 15 * time.Second
	PushCheckBudget   = 60 * time.Second
)

type PushRepo interface { /* the nine methods of Task 7, same signatures */ }
type PushSender interface {
	Send(ctx context.Context, sub webpush.Subscription, keys webpush.Keys, payload []byte) (webpush.Result, error)
}
type PushCipher interface {
	Encrypt(plain string) (string, error)
	Decrypt(enc string) (string, error)
}
type PushUserSettings interface {
	Get(ctx context.Context, userID uuid.UUID, projectID *uuid.UUID, key string) (*model.UserSetting, error)
}
type PushSystemSettings interface {
	Get(ctx context.Context, key string) (*model.SystemSetting, error)
}
type PushDeps struct {
	Repo           PushRepo
	Sender         PushSender
	Cipher         PushCipher
	UserSettings   PushUserSettings
	SystemSettings PushSystemSettings
	Hosts          []string                      // nil: webpush.DefaultHosts
	BaseURL        string
	Now            func() time.Time              // nil: time.Now
	GenerateKeys   func() (webpush.Keys, error)  // nil: webpush.GenerateKeys
}
func NewPushService(d PushDeps) *PushService

type PushSubscribeInput struct{ Endpoint, P256dh, Auth, UserAgent string }

func (s *PushService) PublicKey(ctx context.Context) (string, error)
func (s *PushService) Subscribe(ctx context.Context, info *model.AuthInfo, in PushSubscribeInput) error
func (s *PushService) Unsubscribe(ctx context.Context, info *model.AuthInfo, endpoint string) error
func (s *PushService) SendTest(ctx context.Context, info *model.AuthInfo, endpoint string) error
// Notify sends n to each of the user's devices and returns how many accepted it.
// It deletes a device the push service calls gone, and logs every other failure itself.
func (s *PushService) Notify(ctx context.Context, userID uuid.UUID, n webpush.Notification) int

// pushLanguage is the user's language setting, "en" when unset or unreadable.
func pushLanguage(ctx context.Context, settings PushUserSettings, userID uuid.UUID) string

// push_text.go: every notification's text is built here, and cut here.
func ellipsize(s string, max int) string // s when it has at most max characters, else its first max-1 and "…" (the package's older cutRunes cuts with no ellipsis)
func testNotification(lang, brand, baseURL string) webpush.Notification
```

In `weburl`: `Feed(baseURL string) string` (`<base>/user/feed`), `WorkItemAgentTab(baseURL, namespaceSlug, projectKey string, itemNumber int) string` (`WorkItem(...) + "?tab=agent"`), `WorkItemChat(baseURL, namespaceSlug, projectKey string, itemNumber int, agentKey string) string` (`?tab=assistant`, plus `&agent=<query-escaped key>` when the key is not empty). They mirror `itemAgentTabPath` and `itemChatPath` in `web/src/utils/needsYou.ts`.

Error keys (all `model.NewKeyedError`): `push_endpoint_not_allowed` (`ErrValidation`), `push_subscription_invalid` (`ErrValidation`), `push_subscription_not_found` (`ErrNotFound`), `push_subscription_gone` (`ErrNotFound`), `push_test_too_soon` (`ErrTooManyRequests`), `push_send_failed` (`ErrUnavailable`, param `status`).

Server texts (English; translate the other eight):

| Key | English |
|---|---|
| `push.session.needs_you` | An agent is waiting on you. |
| `push.session.done` | An agent finished and is waiting for your review. |
| `push.chat.reply` | {{agent}} is waiting on your reply. |
| `push.chat.approval` | {{agent}} is waiting for your approval. |
| `push.test.body` | Notifications are on for this device. |

- [ ] **Step 1: Write the failing tests** (`push_test.go`; in-package fakes `pshRepo` (maps, lists in the real `ORDER BY`), `pshSender` (a queue of results, the calls it saw), `pshCipher` (`"enc:" + plain`), with a settable clock)

```go
func TestPush_PublicKey_GeneratesOnceAndReuses(t *testing.T)
// two calls → GenerateKeys ran once; the repo holds the private key as "enc:<private>"; a second
// PushService over the same repo returns the same public key and never generates
func TestPush_PublicKey_LosingTheRaceUsesTheStoredPair(t *testing.T)
// the repo's EnsureKeys answers with another pair than the one offered → PublicKey is the stored one
func TestPush_Subscribe_RefusesUnlistedHost(t *testing.T)   // key push_endpoint_not_allowed, errors.Is ErrValidation, nothing stored
func TestPush_Subscribe_RefusesBadKeys(t *testing.T)
// p256dh not base64; p256dh 64 bytes; p256dh 65 bytes not starting 0x04; auth 15 bytes; endpoint 2049 characters;
// each: key push_subscription_invalid, nothing stored
func TestPush_Subscribe_StoresAndKeepsTwenty(t *testing.T)  // Upsert with the caller's ID, then Prune(caller, 20); a 300-character user agent is stored cut to 255
func TestPush_Unsubscribe_RemovesOnlyTheCallers(t *testing.T)
func TestPush_SendTest_Delivered(t *testing.T)
// the sender got webpush.Payload({title: brand_name setting ("Acme") or "Weaver" without one, body: push.test.body in the
// user's language (setting "de" → the German text), navigate: BaseURL + "/user/feed", tag: "test"}); LastSuccessAt set; nil
func TestPush_SendTest_Gone(t *testing.T)                   // {Gone,410} → the row is deleted; key push_subscription_gone
func TestPush_SendTest_Failed(t *testing.T)                 // {Failed,403} → key push_send_failed with params status "403"; the row stays
func TestPush_SendTest_UnknownEndpoint(t *testing.T)        // key push_subscription_not_found; the sender saw nothing
func TestPush_SendTest_OncePerTenSeconds(t *testing.T)      // a second call 9s later: key push_test_too_soon, ErrTooManyRequests, sender not called; at 10s: allowed; another user is not held back
func TestPush_Notify_SendsToEachDevice(t *testing.T)        // two devices, one {Delivered,201}, one {Gone,404} → returns 1; the gone row is deleted; the other has LastSuccessAt
func TestPush_Notify_NoDevices(t *testing.T)                // returns 0; neither the sender nor the key pair is touched
func TestPush_Notify_KeepsADeviceThePushServiceRefused(t *testing.T) // {Failed,403} → returns 0, the row stays
```

`push_text_test.go`:

```go
func TestEllipsize_NeverSplitsACharacter(t *testing.T)
// 150 × "🙂" cut to 100 → 100 characters, the last "…", utf8.ValidString; 60 × "قرار" cut to 200 likewise;
// exactly 100 characters → unchanged; 101 → 100; and webpush.Payload of a notification built from them is json.Valid
func TestTestNotification(t *testing.T) // title the brand (cut to 100), body push.test.body, navigate <base>/user/feed, tag "test"
```

`i18n_test.go`: `TestPushKeys_InEveryLanguage` — each of the five keys is present in all nine language maps, and no non-English value equals the English one. `weburl_test.go`: `TestFeed`, `TestWorkItemAgentTab` (`https://w.example/d/projects/ADEVT/items/1568?tab=agent` for the default namespace), `TestWorkItemChat` (with key `assistant`; with `my agent` → `agent=my+agent`; with `""` → no `agent`).

- [ ] **Step 2: Run them; they fail** — `cd api && go test ./internal/service/ -run 'TestPush_|TestEllipsize|TestTestNotification' ; go test ./internal/i18n/... ./internal/weburl/...`

- [ ] **Step 3: Implement**

- The key pair is loaded once per process under a mutex: `GetKeys`; on `ErrNotFound`, generate, encrypt the private key, `EnsureKeys`, and decrypt **what came back**.
- A valid subscription: `EndpointAllowed`, endpoint ≤ 2048 characters, `p256dh` decodes (base64url, padded or not) to 65 bytes starting `0x04`, `auth` to 16 bytes.
- The test's limit is a `map[uuid.UUID]time.Time` under a mutex, written on every attempt that passes it.
- `Notify` sends in order, one device after another, and logs a failure with the endpoint's **host** only (an endpoint is a capability URL).

- [ ] **Step 4: Run them; they pass** — `cd api && go test ./internal/service/ -run 'TestPush_|TestEllipsize|TestTestNotification' -race && go test ./internal/i18n/... ./internal/weburl/... -race`

- [ ] **Step 5: Commit**

```bash
git add api/internal/service/push.go api/internal/service/push_text.go api/internal/service/push_test.go api/internal/service/push_text_test.go api/internal/i18n api/internal/weburl
git commit -m "[ADEVT-1568] PushService: the key pair, devices, the test notification and Notify"
```

---

### Task 9: The routes

**Files:**
- Create: `api/internal/handler/push.go`, `push_test.go`
- Modify: `api/cmd/server/main.go` (repositories near `:109`, handlers near `:865`, routes after `/user/preferences` at `:972`), `web/src/i18n/{ar,de,en,es,fr,ja,ko,pt,zh}.json`

**Interfaces:**
- Consumes: `service.PushService` and its error keys (Task 8); `writeData`, `writeError`, `writeErrorFromService(w, status, code, err)`, `model.AuthInfoFromContext`.
- Produces: `NewPushHandler(push *service.PushService) *PushHandler` with `Config`, `Subscribe`, `Unsubscribe`, `Test`; in the server, the variables `pushRepo` and `pushService` (Task 14 uses them).

| Route | Request | Answer |
|---|---|---|
| `GET /api/v1/user/push` | | 200 `{"data":{"public_key":"…"}}` |
| `POST /api/v1/user/push/subscriptions` | `{"endpoint":"…","keys":{"p256dh":"…","auth":"…"}}` (what `PushSubscription.toJSON()` gives) | 204 |
| `DELETE /api/v1/user/push/subscriptions?endpoint=…` | | 204 |
| `POST /api/v1/user/push/test` | `{"endpoint":"…"}` | 200 `{"data":{"delivered":true}}` |

Status and code by sentinel, in the handler's own mapper `handlePushError`: `ErrValidation` → 400 `CodeValidationError`; `ErrNotFound` → 404 `CodeNotFound`; `ErrTooManyRequests` → 429 `CodeRateLimitExceeded`; `ErrUnavailable` → 503 `CodeUnavailable`; anything else → 500, logged. The user agent stored is the request's `User-Agent` header.

- [ ] **Step 1: Write the failing tests** (`push_test.go`: a real `service.PushService` over in-package fakes of `service.PushRepo` and `service.PushSender`, the four routes mounted on a chi router, requests through `router.ServeHTTP`, the caller set with `authRequest`)

```go
func TestPushHandler_SignedOutRefused(t *testing.T)            // each of the four routes without a caller → 401
func TestPushHandler_Config_ReturnsThePublicKey(t *testing.T)
func TestPushHandler_Subscribe_StoresTheDevice(t *testing.T)   // 204; the row has the caller, both keys and the User-Agent header
func TestPushHandler_Subscribe_UnlistedHostHasItsOwnKey(t *testing.T) // https://push.example.org/x → 400, error key push_endpoint_not_allowed
func TestPushHandler_Subscribe_BadKeysRefused(t *testing.T)
// 15-byte auth; non-base64 p256dh; a 10,000-character endpoint on an allowed host → 400 push_subscription_invalid, nothing stored;
// a body that is not JSON → 400 CodeValidationError
func TestPushHandler_Subscribe_MovesTheDeviceToTheCaller(t *testing.T)
// A stores E, B stores E → the row is B's; A's POST /test for E → 404 push_subscription_not_found
func TestPushHandler_Unsubscribe(t *testing.T)                 // 204 and the row is gone; without ?endpoint → 400; another user's endpoint → 204 and that row stays
func TestPushHandler_Test_Answers(t *testing.T)
// {Delivered,201} → 200 {"delivered":true}; {Gone,410} → 404 push_subscription_gone; {Failed,403} → 503 push_send_failed
func TestPushHandler_Test_OncePerTenSeconds(t *testing.T)      // the second request → 429, code RATE_LIMIT_EXCEEDED, key push_test_too_soon
```

- [ ] **Step 2: Run them; they fail** — `cd api && go test ./internal/handler/ -run 'TestPushHandler_'`

- [ ] **Step 3: Implement the handler and wire the server**

```go
pushRepo := repository.NewPushRepository(db)
pushService := service.NewPushService(service.PushDeps{
	Repo: pushRepo, Cipher: encryptor, UserSettings: userSettingRepo, SystemSettings: systemSettingRepo,
	Sender: webpush.NewSender(webpush.Config{Subject: webpush.Subject(cfg.BaseURL)}), BaseURL: cfg.BaseURL,
})
```

(`encryptor` is created at `:279`; build the service after it.) Routes, inside the signed-in group beside `/user/preferences`:

```go
r.Route("/user/push", func(r chi.Router) {
	r.Get("/", pushHandler.Config)
	r.Post("/subscriptions", pushHandler.Subscribe)
	r.Delete("/subscriptions", pushHandler.Unsubscribe)
	r.Post("/test", pushHandler.Test)
})
```

`user` is already a reserved first segment; `reservedSlugs` does not change.

- [ ] **Step 4: Add the six `errors.<key>` texts to all nine web locale files**

| Key | English |
|---|---|
| `errors.push_endpoint_not_allowed` | This browser's notification service isn't one Weaver can send to. |
| `errors.push_subscription_invalid` | The browser sent a subscription Weaver can't use. |
| `errors.push_subscription_not_found` | This device isn't subscribed any more. Turn notifications on again. |
| `errors.push_subscription_gone` | This device isn't subscribed any more. Turn notifications on again. |
| `errors.push_test_too_soon` | Wait a few seconds before sending another test. |
| `errors.push_send_failed` | The notification service refused the message ({{status}}). |

- [ ] **Step 5: Run them; they pass** — `cd api && go build ./... && go test ./internal/handler/ -run 'TestPushHandler_' -race`; `cd web && npx vitest run src/i18n`

- [ ] **Step 6: Commit**

```bash
git add api/internal/handler/push.go api/internal/handler/push_test.go api/cmd/server/main.go web/src/i18n
git commit -m "[ADEVT-1568] Routes to store this device, remove it and send it a test"
```

---

### Task 10: "This device" in Preferences

**Files:**
- Create: `web/src/utils/push.ts`, `web/src/utils/push.test.ts`, `web/src/api/push.ts`, `web/src/hooks/usePush.ts`, `web/src/components/preferences/PushDeviceSection.tsx`, `test/e2e/tests/preferences/push-device.spec.ts`
- Modify: `web/src/utils/pushDevice.ts`, `web/src/pages/NotificationsPage.tsx`, `web/src/contexts/AuthContext.tsx`, `web/src/components/AppShell.tsx:177`, `web/src/i18n/*.json`

**Interfaces:**
- Consumes: the four routes (Task 9); `registerServiceWorker` (Task 2); `getLocalizedError` (`web/src/utils/apiError.ts`); `isCustomerOnly` (`web/src/utils/sidebarNav.ts:85`).
- Produces:

```ts
// web/src/utils/push.ts (pure, no DOM)
export type PushSectionState = 'needs_install' | 'unsupported' | 'blocked' | 'off' | 'on'
export interface PushEnv {
  hasServiceWorker: boolean
  hasPushManager: boolean
  hasNotification: boolean
  standalone: boolean
  appleMobile: boolean
  permission: 'default' | 'granted' | 'denied' | null
  subscribed: boolean
}
export function pushSectionState(env: PushEnv): PushSectionState
export function isAppleMobile(userAgent: string, platform: string, maxTouchPoints: number): boolean
export function applicationServerKey(publicKey: string): Uint8Array // base64url → bytes
export function sameServerKey(current: ArrayBuffer | null, publicKey: string): boolean
export function isPushGoneError(err: unknown): boolean // error key push_subscription_gone or push_subscription_not_found

// web/src/utils/pushDevice.ts (browser side effects)
export function registerServiceWorker(): void
export function readPushEnv(): Promise<PushEnv>
export function turnOnPush(publicKey: string): Promise<void>
export function turnOffPush(): Promise<void>
export function restorePushSubscription(): Promise<boolean> // true when a subscription was stored again

// web/src/api/push.ts
export function getPushConfig(): Promise<{ public_key: string }>
export function storePushSubscription(sub: PushSubscriptionJSON): Promise<void>
export function deletePushSubscription(endpoint: string): Promise<void>
export function sendPushTest(endpoint: string): Promise<void>
```

UI strings (English; translate the other eight). The page's existing `preferences.notifications.description` becomes "Choose how Weaver reaches you: on this device, and by email."

| Key | English |
|---|---|
| `preferences.notifications.device.title` | This device |
| `preferences.notifications.device.description` | Get a notification when something has waited on your Feed for a minute. |
| `preferences.notifications.device.turnOn` | Turn on notifications |
| `preferences.notifications.device.turnOff` | Turn off |
| `preferences.notifications.device.on` | Notifications are on for this device. |
| `preferences.notifications.device.sendTest` | Send a test |
| `preferences.notifications.device.testSent` | Sent |
| `preferences.notifications.device.needsInstall` | On an iPhone or iPad, notifications need the Home Screen app. In Safari, tap Share, then Add to Home Screen. Open Weaver from there and come back to this page. |
| `preferences.notifications.device.unsupported` | This browser can't show notifications. |
| `preferences.notifications.device.blocked` | Notifications are blocked for Weaver in this device's settings. |
| `preferences.notifications.email.title` | Email |

- [ ] **Step 1: Write the failing unit tests** (`push.test.ts`)

```ts
const base: PushEnv = { hasServiceWorker: true, hasPushManager: true, hasNotification: true, standalone: false, appleMobile: false, permission: 'default', subscribed: false }
it.each<[string, Partial<PushEnv>, PushSectionState]>([
  ['an iPhone in a browser tab', { appleMobile: true, hasPushManager: false }, 'needs_install'],
  ['an iPhone, installed', { appleMobile: true, standalone: true }, 'off'],
  ['an iPhone, installed, on an iOS without push', { appleMobile: true, standalone: true, hasPushManager: false }, 'unsupported'],
  ['no service worker', { hasServiceWorker: false }, 'unsupported'],
  ['no Notification', { hasNotification: false }, 'unsupported'],
  ['denied', { permission: 'denied', subscribed: true }, 'blocked'],
  ['granted, no subscription', { permission: 'granted' }, 'off'],
  ['a subscription without permission', { subscribed: true }, 'off'],
  ['granted and subscribed', { permission: 'granted', subscribed: true }, 'on'],
])('%s', (_n, over, want) => expect(pushSectionState({ ...base, ...over })).toBe(want))

it('reads iPhones, iPads and desktop-mode iPads as Apple mobile', () => {
  // ('…iPhone…', 'iPhone', 5) true; ('…Macintosh…', 'MacIntel', 5) true; ('…Macintosh…', 'MacIntel', 0) false; ('…Android…', 'Linux armv81', 5) false
})
it('converts a base64url key to bytes', () => {
  // 'BP__-w' → [4, 255, 255, 251]; a real 87-character VAPID key → 65 bytes starting with 4
})
it('compares the browser\'s key with the server\'s', () => {
  // equal bytes → true; one byte off → false; null → false
})
it('reads both "not subscribed" answers as gone', () => {
  // an axios-shaped error whose response carries error key push_subscription_gone → true; push_subscription_not_found → true; push_send_failed → false
})
```

- [ ] **Step 2: Run them; they fail** — `cd web && npx vitest run src/utils/push.test.ts`

- [ ] **Step 3: Implement `push.ts`, `api/push.ts`, `usePush.ts`** (`usePushConfig()` is a query keyed `['push-config']`; the API module follows `web/src/api/userSettings.ts`). Run the unit tests: PASS.

- [ ] **Step 4: Write the E2E spec** `test/e2e/tests/preferences/push-device.spec.ts`

`stubPush(page, { permission })` is an init script that defines `navigator.serviceWorker` (`register`, `ready`, `getRegistration` resolving a registration whose `pushManager.getSubscription/subscribe` use a fake subscription: `endpoint: 'https://web.push.apple.com/e2e-' + <a random id kept in localStorage>`, `options.applicationServerKey`, `toJSON()` with a valid 65-byte `p256dh` and 16-byte `auth`, `unsubscribe()`), `window.PushManager`, and `window.Notification` (`permission`, `requestPermission` that grants). It keeps "granted" and "subscribed" in `localStorage` so a reload sees the same device. `noPush(page)` deletes `serviceWorker` from `Navigator.prototype` and `PushManager` from `window`.

```ts
test('a browser without push says so', async ({ page, testUser }) => {
  // noPush; open `/preferences/notifications` → the unsupported line; no Turn on button
})
test('an iPhone in a tab is told to install', async ({ browser, testUser }) => {
  // a context with an iPhone user agent, noPush → the needs-install text
})
test('blocked notifications say so', async ({ page, testUser }) => { /* stubPush denied → the blocked line */ })
test('turning on stores the device, a reload keeps it, turning off removes it', async ({ page, testUser }) => {
  // stubPush default → "This device" comes before the "Email" heading; click Turn on notifications
  // → a POST whose URL includes /api/v1/user/push/subscriptions answers 204 → "Notifications are on for this device."
  // reload → still on (and another POST 204: the re-store)
  // click Turn off → a DELETE answers 204 → the Turn on button is back
})
test('a test reports what the push service said', async ({ page, testUser }) => {
  // stubPush granted+subscribed; page.route('**/api/v1/user/push/test') fulfils 200 {"data":{"delivered":true}}
  // → click Send a test → "Sent" inline, no toast
  // then fulfil 404 with error key push_subscription_gone → click → the section shows Turn on notifications again
  // finally Turn off is not needed; delete the stored row through the API in afterEach
})
```

No test lets the real test route run: it would post to Apple. Every test that stored a device removes it (`DELETE …/subscriptions?endpoint=…`) in `afterEach`, so the worker never holds a made-up Apple endpoint.

- [ ] **Step 5: Implement the rest**

- `readPushEnv` reads `!!navigator.serviceWorker`, `'PushManager' in window`, `'Notification' in window`, `matchMedia('(display-mode: standalone)').matches || navigator.standalone === true`, `isAppleMobile(...)`, `Notification.permission`, and whether the registration holds a subscription.
- `turnOnPush(publicKey)` calls `Notification.requestPermission()` **as its first statement, before any `await`** (iOS counts the tap only then); on `granted` it takes `navigator.serviceWorker.ready`, unsubscribes first when `sameServerKey` says the existing subscription was made with another key, subscribes with `{ userVisibleOnly: true, applicationServerKey: applicationServerKey(publicKey) }` (one more unsubscribe-and-subscribe if that throws `InvalidStateError`), and stores `sub.toJSON()`.
- `turnOffPush` deletes the row (ignoring a failure), then unsubscribes in the browser.
- `restorePushSubscription` stores the existing subscription again when permission is `granted`; it does nothing and returns false otherwise.
- `PushDeviceSection`: fetches the public key at mount; shows the state's content from the spec's table; **Turn on** is disabled until the key has loaded; a failure shows through `getLocalizedError`; **Send a test** shows a green tick and "Sent" for 2 s (the `savedId` pattern in `NotificationsPage.tsx`), and `isPushGoneError` drops the local subscription and shows Off. On mount in state `on` it calls `restorePushSubscription()`, and shows Off if that fails.
- `NotificationsPage.tsx`: render `<PushDeviceSection />` first unless `isCustomerOnly(user)`, and put an `<h2>` with `preferences.notifications.email.title` above the two existing sections.
- `AuthContext.tsx`: when `user` becomes set (after `getMe` or a login), `void restorePushSubscription()`. `logout` becomes `() => Promise<void>`: `await Promise.race([turnOffPush(), <2 s timer>]).catch(() => {})`, then today's three lines. `AppShell.tsx:177` calls `void logout()`.

- [ ] **Step 6: Run everything**

Run: `cd web && npx vitest run && npm run lint && npm run typecheck`, then the spec in the Docker stack.
Expected: PASS; 5 E2E tests passed.

- [ ] **Step 7: Commit**

```bash
git add web/src/utils/push.ts web/src/utils/push.test.ts web/src/utils/pushDevice.ts web/src/api/push.ts web/src/hooks/usePush.ts web/src/components/preferences/PushDeviceSection.tsx web/src/pages/NotificationsPage.tsx web/src/contexts/AuthContext.tsx web/src/components/AppShell.tsx web/src/i18n test/e2e/tests/preferences/push-device.spec.ts
git commit -m "[ADEVT-1568] Preferences: turn notifications on for this device, test them, turn them off"
```

After this task a real phone can be checked end to end (the spec's device checklist, steps 1 to 5).

---

### Task 11: A session's wait is recorded when its state is stored

**Files:**
- Modify: `api/internal/repository/loom_session.go:397-406` (`UpdateState`), `api/internal/service/agent_session.go:1959-1962` (`applyState`), `api/internal/service/agent_session_test.go:105` (`asFakeSessions.UpdateState` records the state it was given)
- Create: `api/internal/repository/loom_session_wait_test.go`, `api/internal/repository/loom_session_wait_db_test.go`

**Interfaces:**
- Consumes: `model.LoomSessionState.Since *time.Time` (Task 5); `loom.SessionState.Since` (an RFC 3339 string, `""` when loom sent none); `seedLabelWorld` and `seedLoomSession(t, db, item)` (`api/internal/repository`'s DB tests).
- Produces: `UpdateState` keeps its signature and now maintains `loom_sessions.wait_since` and `wait_notified_at`. The statement is the constant `updateLoomSessionStateQuery`, with `$7` = `st.Since` (NULL when nil), in UTC.

- [ ] **Step 1: Write the failing tests**

`loom_session_wait_test.go`: `TestUpdateLoomSessionStateQuery_Shape` — the constant contains `WHERE id = $1 AND ended_at IS NULL`, `wait_since = CASE`, `wait_notified_at = CASE`, `$7::timestamptz` and `$6::timestamptz`, and **no** bare `$7 ` or `$6 ` inside either `CASE`.

`loom_session_wait_db_test.go`: `TestDB_UpdateState_WaitRule`, one session whose `synced_at` starts at `10:00:00`, the steps in order (times are 2026-01-01 UTC; `since` is what loom reports):

| # | State stored (group, verdict) | at | since | then `wait_since` | `wait_notified_at` |
|---|---|---|---|---|---|
| 1 | `needs_you` | 10:00:30 | 09:00:00 | 10:00:00 (the floor: the previous `synced_at`) | null |
| 2 | mark it told at 10:01:00 with `runSQL`; store `needs_you` again | 10:01:30 | 09:00:00 | 10:00:00 | 10:01:00 |
| 3 | `your_turn`, `done` (asks, then finished: one wait) | 10:01:40 | 09:00:00 | 10:00:00 | 10:01:00 |
| 4 | `needs_you`, a later `since` (a new wait) | 10:02:10 | 10:02:00 | 10:02:00 | null |
| 5 | `working` | 10:03:00 | 10:02:30 | null | null |
| 6 | `needs_you`, no `since` | 10:04:00 | nil | 10:04:00 | null |
| 7 | the same again, no `since` | 10:04:30 | nil | 10:04:00 | null |
| 8 | `working`, then `needs_you` with a `since` in the future | 10:05:10 | 10:06:00 | 10:06:00 (loom's `since`: the start is not capped at now) | null |
| 8b | mark it told at 10:05:20 with `runSQL`; store `needs_you` again, the same `since` | 10:05:40 | 10:06:00 | 10:06:00 | 10:05:20 |
| 8c | the same again, once the clock has passed it | 10:06:30 | 10:06:00 | 10:06:00 | 10:05:20 |
| 9 | `your_turn` with verdict `""` (not on the Feed) | 10:05:20 | 10:05:15 | null | null |

and `TestDB_UpdateState_EndedRowLeftAlone` (an ended row keeps its status and a null `wait_since`), and `TestDB_UpdateState_TwoCallersStoringTheSameChangeAgree` (the same waiting state stored twice: the start is the first call's, and a mark set between the two survives).

In `agent_session_test.go`, beside `TestAgentGet` (`:1931`) and through `Get` as it does: `TestAgentGet_PassesLoomsSince` — loom answers `Since: "2026-12-03T12:00:05.5+02:00"` → the fake was given `Since` equal to `2026-12-03T10:00:05.5Z`; `Since: ""` → nil; `Since: "yesterday"` → nil.

- [ ] **Step 2: Run them; they fail** — `cd api && go test ./internal/repository/ -run TestUpdateLoomSessionStateQuery_Shape ./internal/service/ -run TestAgentGet_PassesLoomsSince` (one package per command).

- [ ] **Step 3: Implement**

The statement, proven against Postgres with exactly these cases (again on 2026-12-17, after the cap on the start was dropped):

```sql
UPDATE loom_sessions
SET status = $2, session_group = NULLIF($3, ''), verdict = NULLIF($4, ''), wait_reason = NULLIF($5, ''),
    synced_at = $6, sync_error = NULL, updated_at = now(),
    wait_since = CASE
        WHEN NOT ($3 = 'needs_you' OR ($3 = 'your_turn' AND $4 = 'done')) THEN NULL
        WHEN wait_since IS NULL
          OR NOT COALESCE(session_group = 'needs_you' OR (session_group = 'your_turn' AND verdict = 'done'), false)
          OR $7::timestamptz > wait_since
        THEN CASE WHEN $7::timestamptz IS NULL THEN $6::timestamptz
                  ELSE GREATEST($7::timestamptz, synced_at) END
        ELSE wait_since END,
    wait_notified_at = CASE
        WHEN NOT ($3 = 'needs_you' OR ($3 = 'your_turn' AND $4 = 'done')) THEN NULL
        WHEN wait_since IS NULL
          OR NOT COALESCE(session_group = 'needs_you' OR (session_group = 'your_turn' AND verdict = 'done'), false)
          OR $7::timestamptz > wait_since
        THEN NULL
        ELSE wait_notified_at END
WHERE id = $1 AND ended_at IS NULL
```

Every right-hand side reads the row as it was before the statement, under its row lock; that is what makes two callers storing the same change agree. The predicate appears three times in this file after Task 12 (here twice, and in `loomSessionWaitsSQL`): a comment on the constant says they change together.

`applyState` parses `st.Since` with `time.Parse(time.RFC3339, …)` (it accepts fractional seconds and offsets) and passes a UTC pointer, nil when blank or unparseable. The model row gains no field: nothing reads the two columns but the claim.

- [ ] **Step 4: Run them; they pass** — `cd api && go test ./internal/repository/ -run 'TestUpdateLoomSessionStateQuery' -race && go test ./internal/service/ -run 'TestAgent' -race && go test ./internal/handler/ -run 'TestAgentSession' -race`, then `make test-db`.

- [ ] **Step 5: Commit**

```bash
git add api/internal/repository/loom_session.go api/internal/repository/loom_session_wait_test.go api/internal/repository/loom_session_wait_db_test.go api/internal/service/agent_session.go api/internal/service/agent_session_test.go
git commit -m "[ADEVT-1568] Storing a session's state records when its wait began"
```

---

### Task 12: The check claims due session waits and sends them

**Files:**
- Modify: `api/internal/repository/loom_session.go` (`needsYouForUserQuery`; new `loomSessionWaitsSQL`, `claimDueWaitsQuery`, `ClaimDueWaits`), `api/internal/repository/loom_session_wait_test.go`, `loom_session_wait_db_test.go`, `api/cmd/worker/main.go` (beside `serverlog.retention`, `:484-497`)
- Create: `api/internal/service/push_feed.go`, `push_feed_test.go`
- Modify: `api/internal/service/push_text.go`, `push_text_test.go`

**Interfaces:**
- Consumes: `PushService.Notify`, `pushLanguage`, `ellipsize`, `PushWaitDelay`, `PushCheckInterval`, `PushCheckBudget`, the `weburl` helpers and the `push.*` texts (Task 8); `model.DueSessionWait` (Task 5).
- Produces:

```go
// repository
func (r *LoomSessionRepository) ClaimDueWaits(ctx context.Context, startedBy, now time.Time) ([]model.DueSessionWait, error)

// service
type FeedPushSessions interface {
	ClaimDueWaits(ctx context.Context, startedBy, now time.Time) ([]model.DueSessionWait, error)
}
type FeedPushChats interface { // its methods arrive in Tasks 13 and 14
}
type FeedPusher interface {
	Notify(ctx context.Context, userID uuid.UUID, n webpush.Notification) int
}
type FeedPushDeps struct {
	Sessions       FeedPushSessions // nil: no session waits (the API process)
	Chats          FeedPushChats    // nil: no chat waits
	Push           FeedPusher
	UserSettings   PushUserSettings
	SystemSettings PushSystemSettings
	BaseURL        string
	Now            func() time.Time // nil: time.Now
	Budget         time.Duration    // 0: PushCheckBudget
}
func NewFeedPushService(d FeedPushDeps) *FeedPushService
// Check claims every wait that is PushWaitDelay old and sends each once.
func (s *FeedPushService) Check(ctx context.Context) error

// push_text.go
func sessionWaitNotification(lang, baseURL string, w model.DueSessionWait) webpush.Notification
```

- [ ] **Step 1: Write the failing tests**

`loom_session_wait_test.go`: `TestSessionWaitsPredicate_SharedByFeedAndClaim` — `needsYouForUserQuery` and `claimDueWaitsQuery` both contain `loomSessionWaitsSQL`; the claim also contains `ls.close_requested_at IS NULL`, `u.is_active`, `ls.wait_notified_at IS NULL` and `RETURNING`.

`loom_session_wait_db_test.go` (seed: the world's user made the item's assignee and a `member` of its project, one session put in `needs_you` through `UpdateState` so `wait_since` is known):

```go
func TestDB_ClaimDueWaits_OnceEach(t *testing.T)
// startedBy before wait_since → none. startedBy = wait_since → one row: the session, the assignee, the namespace slug,
// project key, item number and title, group "needs_you", the wait reason, WaitSince. Again → none.
func TestDB_ClaimDueWaits_AnsweredInsideTheMinute(t *testing.T) // UpdateState to "working" before the claim → none
func TestDB_ClaimDueWaits_OnlyWhatTheFeedShows(t *testing.T)
// each of: no assignee; the assignee not a member; the assignee inactive; the item deleted; the project deleted;
// close_requested_at set; the row ended → none
func TestDB_ClaimDueWaits_AssignedLater(t *testing.T)   // unassigned and old → none; assign → claimed on the next call
func TestDB_ClaimDueWaits_NewWaitAfterAClaim(t *testing.T) // claimed; UpdateState with a later since → due again a minute after it
```

`push_text_test.go`:

```go
func TestSessionWaitNotification(t *testing.T)
// title "ADEVT-1568 PWA for iPhone 15" (a 150-character item title is cut to 100); navigate "https://w.example/d/projects/ADEVT/items/1568?tab=agent" (default namespace → "d");
// tag "session:<id>:<WaitSince unix>"; body: the wait reason when there is one (cut to 200);
// needs_you without one → push.session.needs_you; your_turn without one → push.session.done; lang "de" → the German text
```

`push_feed_test.go` (fakes `fpSessions`, `fpPusher`):

```go
func TestFeedPush_Check_SendsOnce(t *testing.T)
// the claim was asked with startedBy = now - 60s and now; one Notify for the assignee carrying sessionWaitNotification's result;
// a second Check (the fake has nothing more) sends nothing and returns nil
func TestFeedPush_Check_NoDeviceIsNotAnError(t *testing.T) // Notify returns 0 → Check returns nil
func TestFeedPush_Check_ClaimErrorIsReturned(t *testing.T) // wrapped, errors.Is the fake's error; no Notify
func TestFeedPush_Check_StopsAtBudget(t *testing.T)
// Budget 50ms; three waits claimed; the pusher blocks until its context ends → Check returns within 1s with an error
// containing "2 claimed waits were not sent"; a later Check with a working pusher returns nil and sends
func TestFeedPush_Check_NilSessionsAndChats(t *testing.T) // returns nil, touches nothing
```

- [ ] **Step 2: Run them; they fail** — `cd api && go test ./internal/service/ -run 'TestFeedPush_|TestSessionWaitNotification'`

- [ ] **Step 3: Implement**

`loomSessionWaitsSQL` is `(ls.session_group = 'needs_you' OR (ls.session_group = 'your_turn' AND ls.verdict = 'done'))`; `needsYouForUserQuery` is rebuilt from it without changing its text otherwise. The claim, proven against Postgres (`$1` = `startedBy`, `$2` = `now`):

```sql
UPDATE loom_sessions ls
SET wait_notified_at = $2
FROM work_items w, projects p, namespaces ns, project_members pm, users u
WHERE w.id = ls.work_item_id AND p.id = w.project_id AND ns.id = p.namespace_id
  AND pm.project_id = p.id AND pm.user_id = w.assignee_id AND pm.role IN ('owner', 'admin', 'member', 'viewer')
  AND u.id = w.assignee_id AND u.is_active
  AND ls.ended_at IS NULL AND ls.close_requested_at IS NULL
  AND <loomSessionWaitsSQL>
  AND w.deleted_at IS NULL AND p.deleted_at IS NULL
  AND ls.wait_since <= $1 AND ls.wait_notified_at IS NULL
RETURNING ls.id, w.assignee_id, ns.slug, p.key, w.item_number, w.title, ls.session_group, COALESCE(ls.wait_reason, ''), ls.wait_since
```

It is the Feed's own rule (`needsYouForUserQuery`) for every user at once, and it claims whether or not the assignee has a device.

`Check`: derive a context with the budget; claim; for each claimed wait, in order: if the context has ended, count it as dropped, else build the notification in the user's language and `Notify`. Return `errors.Join` of the claim errors and, when any were dropped, `fmt.Errorf("push check ran out of time: %d claimed waits were not sent", n)`. Claiming before sending is the design: a crash or a spent budget loses that buzz rather than repeating it.

Worker (`api/cmd/worker/main.go`), outside the loom block so it is always scheduled:

```go
pushService := service.NewPushService(service.PushDeps{ /* as in the server, Task 9 */ })
feedPush := service.NewFeedPushService(service.FeedPushDeps{
	Sessions: repository.NewLoomSessionRepository(db), Push: pushService,
	UserSettings: userSettingRepo, SystemSettings: systemSettingRepo, BaseURL: cfg.BaseURL,
})
scheduler.Add(workers.PeriodicTask{Name: "push.feed", Interval: service.PushCheckInterval, Fn: feedPush.Check})
```

It is a task of its own with a time budget, the exception `api/internal/workers/CLAUDE.md` allows to "never block a `Fn`". The scheduler records each run in the server log, as it does for `loom.sync`; that is accepted.

- [ ] **Step 4: Run them; they pass** — `cd api && go build ./... && go test ./internal/service/ -run 'TestFeedPush_|TestSessionWaitNotification|TestPush_' -race && go test ./internal/repository/ -run 'TestSessionWaitsPredicate' -race`, then `make test-db`.

- [ ] **Step 5: Commit**

```bash
git add api/internal/repository/loom_session.go api/internal/repository/loom_session_wait_test.go api/internal/repository/loom_session_wait_db_test.go api/internal/service/push_feed.go api/internal/service/push_text.go api/internal/service/push_feed_test.go api/internal/service/push_text_test.go api/cmd/worker/main.go
git commit -m "[ADEVT-1568] A session that has waited a minute buzzes its assignee's devices once"
```

After this task the device checklist's steps 6 to 8 can be checked on a phone.

---

### Task 13: Chat verdicts

**Files:**
- Modify: `api/internal/repository/assistant.go` (`clearAttentionQuery`, `setAttentionQuery`; new `claimDueAttentionQuery`, `ClaimDueAttention`), `api/internal/repository/assistant_test.go` (`TestClearAttentionQuery_Shape` `:46`, `TestSetAttentionQuery_Shape` `:63`), `api/internal/service/push_feed.go`, `push_text.go`, `push_feed_test.go`, `push_text_test.go`, `api/cmd/worker/main.go`
- Create: `api/internal/repository/assistant_push_db_test.go`

**Interfaces:**
- Consumes: `model.DueChatWait` (Task 5); `FeedPushService` (Task 12); `model.SettingFeatureAssistantWaiting`, read as `AssistantService.waitingOn` reads it (`api/internal/service/assistant.go:319`: a JSON bool, off on any error); `seedConversation` in the repository's DB tests.
- Produces:

```go
func (r *AssistantRepository) ClaimDueAttention(ctx context.Context, startedBy, now time.Time) ([]model.DueChatWait, error)
// FeedPushChats gains:
ClaimDueAttention(ctx context.Context, startedBy, now time.Time) ([]model.DueChatWait, error)
func chatWaitNotification(lang, baseURL string, w model.DueChatWait) webpush.Notification
```

- [ ] **Step 1: Write the failing tests**

`assistant_test.go`: both existing shape tests also require `attention_notified_at = NULL`; `TestClaimDueAttentionQuery_Shape` requires `c.closed_at IS NULL`, `wi.deleted_at IS NULL`, `p.deleted_at IS NULL`, `a.deleted_at IS NULL`, `u.global_role = 'admin'`, `u.is_active`, `c.attention_verdict = 'needs_you'`, `c.attention_notified_at IS NULL`.

`assistant_push_db_test.go` (the chat's owner made an admin with `runSQL`; a verdict stored through `SetAttention`, its `attention_at` moved back with `runSQL`):

```go
func TestDB_ClaimDueAttention_OnceEach(t *testing.T)
// one row: the chat, its owner, the item's namespace, key, number and title, the agent's key and name, the gist, AttentionAt; again → none
func TestDB_ClaimDueAttention_OnlyWhatTheFeedShows(t *testing.T)
// each of: verdict "done"; under a minute old; the chat closed; the item deleted; the agent deleted;
// the owner no longer an admin; the owner inactive; a General chat (no item) → none
func TestDB_Attention_ANewTurnOrVerdictClearsTheMark(t *testing.T)
// claimed; ClearAttention → attention_notified_at is null; SetAttention again → null, and due again a minute after it
func TestDB_FeedPushBackfill_LeavesNothingDue(t *testing.T)
// a waiting session and a chat with a verdict, their new columns set to null as before the migration; run the UPDATE
// statements of migrations/000123_feed_push.up.sql (read the file from disk, drop its "--" comment lines, split on ";", keep those starting "UPDATE", and require exactly two)
// with runSQL; ClaimDueWaits and ClaimDueAttention with startedBy an hour ahead → none
```

`push_text_test.go`: `TestChatWaitNotification` — title as a session's; navigate `…/items/1568?tab=assistant&agent=assistant`; tag `chat:<id>:<AttentionAt unix>`; body `Assistant: Which file?` with a gist (the whole body cut to 200), `push.chat.reply` with `agent` = the agent's name without one.

`push_feed_test.go`:

```go
func TestFeedPush_Check_ChatVerdicts(t *testing.T)
// setting on → ClaimDueAttention asked with now-60s and now; one Notify for the owner with chatWaitNotification's result
func TestFeedPush_Check_ChatVerdictsOffClaimsNothing(t *testing.T) // setting off, missing or unreadable → ClaimDueAttention never called
func TestFeedPush_Check_OneClaimFailingDoesNotStopTheOther(t *testing.T)
// the session claim fails → the chat claim still runs and sends; the error is returned
```

- [ ] **Step 2: Run them; they fail.**

- [ ] **Step 3: Implement**

The claim, proven against Postgres:

```sql
UPDATE assistant_conversations c
SET attention_notified_at = $2
FROM work_items wi, projects p, namespaces n, assistant_agents a, users u
WHERE wi.id = c.work_item_id AND p.id = wi.project_id AND n.id = p.namespace_id
  AND a.id = c.agent_id AND a.deleted_at IS NULL
  AND u.id = c.user_id AND u.is_active AND u.global_role = 'admin'
  AND c.closed_at IS NULL AND wi.deleted_at IS NULL AND p.deleted_at IS NULL
  AND c.attention_verdict = 'needs_you' AND c.attention_at <= $1 AND c.attention_notified_at IS NULL
RETURNING c.id, c.user_id, n.slug, p.key, wi.item_number, wi.title, a.key, a.name, COALESCE(c.attention_gist, ''), c.attention_at
```

`Check` claims sessions, then (with `Chats` set and the setting on) chat verdicts, then sends all of them under the one budget. The worker passes `Chats: repository.NewAssistantRepository(db)`.

- [ ] **Step 4: Run them; they pass** — `cd api && go build ./... && go test ./internal/repository/ -run 'Attention' -race && go test ./internal/service/ -run 'TestFeedPush_|TestChatWaitNotification|TestAssistant' -race && go test ./internal/handler/ -run 'TestAssistant' -race`, then `make test-db`.

- [ ] **Step 5: Commit**

```bash
git add api/internal/repository/assistant.go api/internal/repository/assistant_test.go api/internal/repository/assistant_push_db_test.go api/internal/service/push_feed.go api/internal/service/push_text.go api/internal/service/push_feed_test.go api/internal/service/push_text_test.go api/cmd/worker/main.go
git commit -m "[ADEVT-1568] A chat that has asked for a minute buzzes its owner's devices once"
```

---

### Task 14: Chat approvals

**Files:**
- Modify: `api/internal/service/assistant.go` (`AssistantDeps` `:159`, `assistantState` `:244`, `NewAssistantService` `:270`, and the four places `st.pending` changes: `:1080`, `:2223-2227`, `:2236`, `:2286`), `api/internal/repository/assistant.go` (`pushChatTargetQuery`, `PushTarget`), `api/internal/repository/assistant_test.go`, `assistant_push_db_test.go`, `api/internal/service/push_feed.go`, `push_text.go`, `push_feed_test.go`, `push_text_test.go`, `api/cmd/server/main.go` (before `assistantDeps`, `:698`)
- Create: `api/internal/service/assistant_push_test.go`

**Interfaces:**
- Consumes: `model.PushChatTarget` (Task 5); `FeedPushService` (Tasks 12, 13); `pushService` and `assistantRepo` (`:639`) in the server; the assistant tests' `newAsvEnv`, `e.itemConv`, `e.emit`, `eventually` (`api/internal/service/assistant_test.go:787-877`).
- Produces:

```go
// service/assistant.go
type AssistantPush interface {
	// ApprovalWaiting says an approval on this conversation has been pending for PushWaitDelay.
	ApprovalWaiting(ctx context.Context, conversationID uuid.UUID)
}
// AssistantDeps gains:
Push      AssistantPush                                            // nil: approvals never notify
AfterFunc func(d time.Duration, f func())                          // nil: time.AfterFunc
// assistantState gains:
approvalNotified bool // this stretch of pending approvals has notified

// repository
func (r *AssistantRepository) PushTarget(ctx context.Context, conversationID uuid.UUID) (*model.PushChatTarget, error) // model.ErrNotFound

// service/push_feed.go: FeedPushChats gains PushTarget (same signature), and
func (s *FeedPushService) ApprovalWaiting(ctx context.Context, conversationID uuid.UUID)
func approvalNotification(lang, baseURL string, t model.PushChatTarget, conversationID uuid.UUID, at time.Time) webpush.Notification
```

- [ ] **Step 1: Write the failing tests**

`assistant_push_test.go` (the env gets a fake `AfterFunc` that records `(d, f)` and never fires by itself, and a fake `AssistantPush` that records conversations; "fire n" calls the n-th recorded `f`):

```go
func TestAssistantPush_PendingAMinuteNotifiesOnce(t *testing.T)
// an item chat; Send; emit an approval request "a1" → one timer with d == 60s; fire it → the push fake got the conversation once;
// fire it again → still once
func TestAssistantPush_AnsweredInsideTheMinute(t *testing.T) // a1 requested, then resolved; fire → nothing
func TestAssistantPush_SecondApprovalOfAStretch(t *testing.T)
// a1, then a2; a1 resolved; fire a1's timer → nothing; fire a2's → one. And: a1 notified, a2 requested in the same stretch,
// fire a2's → still one
func TestAssistantPush_ANewStretchNotifiesAgain(t *testing.T)
// a1 notified; then each of {a1 resolved, the turn done, the process crashed mid-turn, a new Send} empties the list;
// a new request "b1"; fire → a second notification (a table over the four)
func TestAssistantPush_AutoApprovalArmsNoTimer(t *testing.T) // an unattended run's approval → AfterFunc never called
func TestAssistantPush_NilPushArmsNoTimer(t *testing.T)
func TestAssistantPush_FiredAfterTheChatIsForgotten(t *testing.T) // the state dropped before the timer fires → nothing, no panic
```

`assistant_test.go` (repository): `TestPushChatTargetQuery_Shape` — the same eight conditions as the claim's shape test except the verdict's and the mark's. `assistant_push_db_test.go`: `TestDB_PushTarget` — an admin's open item chat → its owner, item and agent; a General chat, a closed chat, a deleted item or agent, an owner who is no longer an active admin → `ErrNotFound`.

`push_feed_test.go`:

```go
func TestFeedPush_ApprovalWaiting_Sends(t *testing.T)
// one Notify for the owner: body push.chat.approval with the agent's name, navigate the chat's URL,
// tag "chat:<conversation>:approval:<now unix>"
func TestFeedPush_ApprovalWaiting_NoTargetIsQuiet(t *testing.T) // PushTarget → ErrNotFound → no Notify, nothing logged as an error
```

- [ ] **Step 2: Run them; they fail.**

- [ ] **Step 3: Implement**

- Where a non-auto approval is appended (`:2223-2224`), and `s.push != nil`: `s.afterFunc(PushWaitDelay, func() { s.approvalWaited(conv, ev.ApprovalID) })`.
- `approvalWaited` takes `s.mu`; returns unless the state exists, holds that approval in `pending`, and `approvalNotified` is false; sets the mark; releases the lock; then calls `s.push.ApprovalWaiting(s.bg, conv)`. The call is made outside the lock.
- After each of the four changes to `st.pending`, call one helper that clears `approvalNotified` when the list is empty. `dropState` and `forget` delete the state and the mark with it.
- A timer is never stopped: it checks on firing.
- `PushTarget`, proven against Postgres:

```sql
SELECT c.user_id, n.slug, p.key, wi.item_number, wi.title, a.key, a.name
FROM assistant_conversations c
JOIN work_items wi ON wi.id = c.work_item_id
JOIN projects p ON p.id = wi.project_id
JOIN namespaces n ON n.id = p.namespace_id
JOIN assistant_agents a ON a.id = c.agent_id AND a.deleted_at IS NULL
JOIN users u ON u.id = c.user_id AND u.is_active AND u.global_role = 'admin'
WHERE c.id = $1 AND c.closed_at IS NULL AND wi.deleted_at IS NULL AND p.deleted_at IS NULL
```

  A General or temporary chat has no item and so no target: that is how "item chats only" holds without the assistant service knowing which kind it has.
- `ApprovalWaiting` notifies whether or not `feature_assistant_waiting` is on (the Feed lists approvals either way).
- Server: build `feedPush := service.NewFeedPushService(service.FeedPushDeps{Chats: assistantRepo, Push: pushService, UserSettings: userSettingRepo, SystemSettings: systemSettingRepo, BaseURL: cfg.BaseURL})` and set `Push: feedPush` in `assistantDeps`.

- [ ] **Step 4: Run them; they pass** — `cd api && go build ./... && go test ./internal/service/ -run 'TestAssistant|TestFeedPush_' -race && go test ./internal/handler/ -run 'TestAssistant' -race && go test ./internal/repository/ -run 'TestPushChatTargetQuery' -race`, then `make test-db`.

- [ ] **Step 5: Commit**

```bash
git add api/internal/service/assistant.go api/internal/service/assistant_push_test.go api/internal/repository/assistant.go api/internal/repository/assistant_test.go api/internal/repository/assistant_push_db_test.go api/internal/service/push_feed.go api/internal/service/push_text.go api/internal/service/push_feed_test.go api/internal/service/push_text_test.go api/cmd/server/main.go
git commit -m "[ADEVT-1568] A chat approval pending for a minute buzzes its owner's devices once"
```

---

### Task 15: Docs

**Files:**
- Modify: `README.md` (the feature list near `:84-99`), `MANUAL_INSTALL.md`, `.env.template:34`, `docs/ARCHITECTURE.md`, `RELEASE_NOTES.md`, `docs/claude/INDEX.md`, `CLAUDE.md` (root)
- Create: `docs/claude/feed-push-notifications.md`

- [ ] **Step 1: Write them**

- **`README.md`:** one feature line: installable on a phone's Home Screen; a notification when something has waited on the Feed for a minute.
- **`MANUAL_INSTALL.md`:** a section "Phone notifications": HTTPS is required; the API and the worker need outbound HTTPS to `*.push.apple.com`, `fcm.googleapis.com`, `updates.push.services.mozilla.com` and `*.notify.windows.com`; `BASE_URL` must be the address phones open; raise `JWT_EXPIRY` (`720h`, say) so the installed app is not signed out daily; installing on an iPhone (iOS 16.4 or later: Safari, Share, Add to Home Screen, sign in, Preferences → Notifications → Turn on). `.env.template`: a comment above `JWT_EXPIRY` saying the same in one line.
- **`docs/ARCHITECTURE.md`:** the two tables and three columns; the wait rule and why it lives in `UpdateState`; the `push.feed` task (claim, then send; at most once); approvals timed in the API; the sender and its host rule; the service worker (notification-only, no cache); the four routes.
- **`RELEASE_NOTES.md`:** the feature, and that an expired sign-in now returns to the page it was on.
- **`docs/claude/feed-push-notifications.md`** (symptom, cause, rule, as the other guides): claim before send, never the reverse; `synced_at` is "last tried to read loom", not "last read it" (`SetSyncError` writes it too); the Feed's predicate lives in `loomSessionWaitsSQL` and twice more in `updateLoomSessionStateQuery`, and the three change together; nginx: only `=` and `^~` locations beat the regex one-year rule, and an `add_header` in a location drops the server block's headers; `Notification.requestPermission()` before any `await`; insets only through the `--safe-*` variables; E2E cannot run a real service worker (not a secure context) and must never let the real test route run (it posts to Apple); the device limit prunes by `updated_at`, because a moved device keeps its old `created_at`; the device checklist from the spec, for after a deploy.
- **`docs/claude/INDEX.md`:** list the guide. **Root `CLAUDE.md`**, under "Always / Never", one rule linking it (the lint fails a guide no rule links): **send a phone notification only through `PushService.Notify`, for a wait claimed first, and keep `web/public/sw.js` without a `fetch` handler**; why in one clause; **Enforced** by `TestFeedPush_Check_SendsOnce`, `TestSender_RefusesUnlistedHost` and `web/src/pwa/sw.test.ts`. Keep the line under 1,200 bytes.

- [ ] **Step 2: Lint** — `make lint-docs`. Expected: `Docs lint passed`. Check the headroom first with `cd tools && go run ./claudemd -root .. -v`.

- [ ] **Step 3: Commit**

```bash
git add README.md MANUAL_INSTALL.md .env.template docs/ARCHITECTURE.md RELEASE_NOTES.md docs/claude/feed-push-notifications.md docs/claude/INDEX.md CLAUDE.md
git commit -m "[ADEVT-1568] Docs: phone notifications, installing on an iPhone, and the traps"
```

---

### Task 16: The gates on the merged tree

**Files:** none of your own.

- [ ] **Step 1: Merge `main` again** — `git merge -m "[ADEVT-1568] Merge main" main` (never git's own merge message: every commit carries the prefix). If it brought a migration numbered 000123 or above, renumber this branch's pair to the next free number (`git mv`), and run `make lint-docs` again.

- [ ] **Step 2: Unit gates** — `GOFLAGS=-p=2 make test` (submit with `--mem 4`). Expected: Go, MCP, web (lint, Vitest, build), docs lint and CI lint all pass; `api/internal/webpush` shows coverage ≥ 80%, and `service`, `handler` and `repository` are no lower than on `main`.

- [ ] **Step 3: Database gate** — `make test-db`. Expected: PASS, every `TestDB_` of Tasks 7, 11, 12, 13 and 14 among them.

- [ ] **Step 4: E2E gate** — `make test-e2e` (submit with `--lock weaver-e2e --mem 4`). Expected: the suite passes, the four new specs among them (`pwa-assets`, `safe-area`, `login-expired-redirect`, `push-device`), and the existing layout specs still green.

- [ ] **Step 5: Hand over** — open the pull request, comment the summary with the branch and the pull request on ADEVT-1568, and move the item to Review. The pull request says what no test here can show and lists the spec's nine-step device checklist for the owner to run on the iPhone after a deploy.

