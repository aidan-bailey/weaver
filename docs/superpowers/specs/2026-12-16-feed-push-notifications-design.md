---
status: approved
item: ADEVT-1568
---

# Phone notifications for the Feed, and Weaver on the iPhone home screen

## Intent

The owner runs many loom agent sessions and item chats at once, mostly from a desk. Each one stops
when it needs an answer, and the only way to learn that today is to look at Weaver: the Feed page
(`/user/feed`, titled "Need yous") lists what waits. Away from the desk, a session can wait for
hours.

Weaver gets **push notifications for the Feed**. When something has waited on a user's Feed for a
minute, their phone buzzes, and a tap opens that item. The minute is deliberate: at the desk the
owner answers within it and the phone stays quiet; away from it they hear within a minute or two.

An iPhone delivers web push only to a site added to the Home Screen, so Weaver also becomes an
**installable web app**: a manifest, an icon and a service worker. That is groundwork for the
notifications, not a goal of its own. The target device is the owner's iPhone 15 (iOS 17 or later).
Nothing is iPhone-only: any browser with Web Push gets the same.

## Goals

- Added to an iPhone's Home Screen, Weaver opens full-screen under its own icon and name, with no
  control hidden under the Dynamic Island or the home indicator.
- A signed-in user turns notifications on for the device in their hand with one tap in
  Preferences, can send that device a test, and can turn them off again.
- An entry that has been on a user's Feed for one minute produces exactly one notification on each
  of that user's devices. An entry is an agent session waiting on them (it asks something, or it
  finished and awaits review) or an item chat waiting on them (an approval, or a turn that asked
  them something).
- An entry answered within the minute produces none.
- A new wait on the same session or chat (answered, then waiting again) notifies again, even when
  only a few seconds passed between the two waits.
- A tap opens the installed app on the item's Agent tab or chat.
- Nothing buzzes for a wait that began before the feature first ran, or before the user had a
  device turned on.

## Non-goals

- Push for the moments Weaver emails about (assignment, comments, status changes, SLA breach,
  blockers resolved, membership). The owner wants those later; the sender built here is the one
  they will use.
- Switches per project or per kind of entry. There is one switch per device.
- Offline use. The service worker caches nothing and answers no request.
- A count on the app icon.
- Withdrawing a notification when its entry is answered elsewhere. iOS shows every push, so none
  can be recalled silently; it stays until dismissed.
- Reminders. A wait buzzes once; one that is ignored, or whose buzz was lost, does not buzz again.
- A sign-in that renews itself. How long a sign-in lasts stays the instance's `JWT_EXPIRY`.
- Signing in through an OAuth provider inside the installed app. iOS can hand the provider's page
  to Safari, whose storage is separate; it is untested here. The owner signs in with a password.
- Telling a second person when a waiting item is reassigned after its notification went out.
- The installed app carrying the instance's configurable brand name. The manifest is a static file
  and says "Weaver"; iOS lets the user rename it when adding.
- Drawing under a translucent status bar.
- Rotating the server's push keys.
- A native app, the App Store, or a relay service (ntfy, Pushover, Telegram).
- An MCP tool. `mcp/` and the MCPB bundle are untouched.

## Anti-goals

These would make the feature a failure even if it works as specified.

- **A phone that buzzes while the owner is answering at the desk.** They would turn it off, forget
  to turn it on when leaving, and the feature would be dead. The one-minute wait exists for this.
- **A second buzz for the same wait, or a buzz for something that no longer waits.**
- **A wait that never buzzes because two code paths each left it to the other.** Five callers in
  two processes store session state; the design must not depend on which one saw the change.
- **The server sending a request to an address a user chose.** A push subscription is a URL the
  browser hands over.
- **A service worker that keeps serving an old app after an upgrade.**
- **Any new way for a session row to end, or any new reader of loom's stream.** The root
  `CLAUDE.md` forbids both.

## Constraints

### What iOS requires

From WebKit's notes on Web Push for Home Screen web apps (iOS 16.4) and Declarative Web Push
(iOS 18.4):

- Push works only in a web app added to the Home Screen, whose manifest has `display: standalone`
  (or `fullscreen`). A Safari tab has no `PushManager`.
- The permission prompt appears only in response to a tap inside the web app.
- A subscription must be `userVisibleOnly`: every push has to show a notification.
- The push service's hosts are under `push.apple.com`.
- A Home Screen web app has storage of its own, apart from Safari's. Weaver keeps its sign-in
  token in `localStorage`, so the installed app starts signed out.
- Service workers and push need HTTPS. The owner's instance has it; `localhost` counts as secure
  for desktop browsers in dev.

### What the codebase fixes

- **One method writes session state.** `LoomSessionRepository.UpdateState`
  (`api/internal/repository/loom_session.go`) is an unconditional UPDATE that returns only an
  error. Its one caller is `AgentSessionService.applyState`, which the API's live feed, `Get` (per
  request), the worker's `loom.sync` (every 30 s), the close machine and `readPromptState` all
  reach. Only `loom.sync` always runs; the API's feed runs only while a page has the item open.
- **What "on the Feed" means for a session** is `needsYouForUserQuery` (same file): the session is
  not ended and not being closed, its group is `needs_you` or it is `your_turn` with verdict
  `done`, and its item is assigned to the user, who is a member of the project.
- **What it means for a chat** is `chatWaitsOnYou` (`web/src/utils/needsYou.ts`): an item chat
  with a pending approval, or with a stored verdict `needs_you` and no turn in flight. The verdict
  is stored (`assistant_conversations.attention_*`, cleared when a turn starts) and shown only
  while the `feature_assistant_waiting` setting is on. The pending approval is not stored: it
  lives in the API process's memory (`AssistantService`, `st.pending`), and the worker cannot see
  it. The assistant routes are admin-only.
- **Notifications today are emails**, sent by worker tasks, in the user's language (the global
  user setting `language`, read by `getUserLanguage`; texts in `api/internal/i18n`).
- **Secrets at rest** go through `crypto.Encryptor` (AES-256-GCM, keyed by `ENCRYPTION_KEY`, else
  derived from `JWT_SECRET`), as the SMTP password does in `system_settings`.
- **The worker's periodic tasks** run from `Scheduler`; a task that does slow work gets a task of
  its own with a time budget (`api/internal/workers/CLAUDE.md`).
- **The web image's nginx** (`docker/nginx.conf`) gives every `.js`, `.png` and `.svg` a one-year
  immutable cache. That is right for Vite's hashed files and wrong for a service worker and icons
  at fixed addresses.
- **The live instance runs a vendored compose file**, so a new environment variable or container
  would need a manual change there. This design adds neither.

## Approaches

Three ways to turn "landed on the Feed" into one notification a minute later were considered.

1. **Record each wait where its state is stored; a timed check sends what is due. (Chosen.)**
   The write that stores a session's state also records when the wait began. A chat's stored
   verdict gets the same marker. A worker task finds waits older than a minute that nobody was
   told about, claims each in one statement, and sends. The claim makes it once-only across
   processes and restarts, and the delay needs no extra machinery. It costs up to 15 seconds of
   added latency and three new columns on two existing tables.
2. **Compare the Feed with a separate ledger on a timer.** It changes no existing write. But a
   session's stored state carries nothing that tells one wait from the next, so when the user
   answers and the agent asks again within one tick, the ledger sees one unbroken wait and the
   second question never buzzes. A question-and-answer exchange with an agent has exactly that
   rhythm. Rejected.
3. **Publish an event the moment a wait starts, and deliver it late.** This is how emails are
   sent, but the queue is not a timer, and whether to buzz depends on what is true a minute
   later. It needs a timer and a re-check bolted on, which is approach 1 with more parts and a
   new event name to keep in step. Rejected.

The owner steers by outcome and left the mechanism to the designer; approach 1 was put to them
and stands.

Chat approvals are the exception inside approach 1: they exist only in the API's memory, so only
the API can time them (see [Chat approvals](#chat-approvals)).

For delivery, standard Web Push with keys the server generates (VAPID) was chosen over a relay
service: it needs no account or second app, the tap opens the installed Weaver, and the push
services relay a payload they cannot read.

## What the user sees

### Installing

In Safari on the iPhone: Share, then Add to Home Screen. Weaver appears with its icon and name,
opens without Safari's bars, and asks for a sign-in once (its storage is its own).

### Turning it on

Preferences → Notifications gains a first section, **This device**, above the existing
per-project toggles, which gain the heading **Email**. The section is hidden from customer-only
users, who have no Feed.

```
Notifications
──────────────────────────────────────────────
This device
  Get a notification when something has waited
  on your Feed for a minute.

  [ Turn on notifications ]

Email
  ▸ ADEVT  Agentic development            (as today)
```

Once on:

```
This device
  ✓ Notifications are on for this device.
  [ Send a test ]   [ Turn off ]
```

The section shows one of these states:

| State | When | What it shows |
|---|---|---|
| Needs installing | An iPhone or iPad in a browser tab (no `PushManager`, not standalone) | How to add Weaver to the Home Screen, and to come back here from the installed app |
| Not supported | No service worker, push or notification support, or not a secure context | One line saying this browser can't show notifications |
| Blocked | The device's permission is `denied` | That notifications are blocked for Weaver in the device's settings |
| Off | Supported, no subscription | The explanation and **Turn on notifications** |
| On | Permission granted and a subscription the server holds | The tick, **Send a test** and **Turn off** |

**Send a test** sends one notification to this device only and reports the result inline: an
inline green tick on success (never a toast), or the error through `getLocalizedError`. It is the
owner's one tool for checking the whole chain on a real phone, so it must never report success
when nothing was accepted by the push service.

Signing out turns the device off first (best effort).

### The notification

```
┌────────────────────────────────────────────┐
│ [W] Weaver                            now  │
│ ADEVT-1568 PWA for iPhone 15               │
│ Which approach should I take?              │
└────────────────────────────────────────────┘
```

| Entry | Title | Body | Tap opens |
|---|---|---|---|
| Session asks (`needs_you`) | `<KEY>-<N> <item title>` | The stored wait reason; without one, "An agent is waiting on you." | The item with `?tab=agent` |
| Session finished (`your_turn`, `done`) | same | The stored wait reason; without one, "An agent finished and is waiting for your review." | same |
| Chat asked something | same | `<agent name>: <the verdict's gist>`; without a gist, "<agent name> is waiting on your reply." | The item with `?tab=assistant&agent=<key>` |
| Chat approval | same | "<agent name> is waiting for your approval." | same |
| Test | The brand name | "Notifications are on for this device." | `/user/feed` |

The fixed sentences are in the user's language, as emails are. Titles are cut at 100 characters
and bodies at 200, with an ellipsis. Links are absolute, built from `BASE_URL` with the helpers in
`api/internal/weburl`, which gain the two query forms above.

Ten waits coming due together are ten notifications; iOS groups them. Item titles and agents'
questions show on the lock screen, subject to the phone's own preview setting.

### How long it takes

The minute counts from when the wait began. A session's wait is seen at once while any page has
the item open, and within 30 seconds otherwise (`loom.sync`); the check runs every 15 seconds. So
a buzz lands 60 to 75 seconds after the wait starts, and never later than about 105 seconds.

## Design

### 1. The installable app

New static files under `web/public/` (Vite copies the directory to the site root; it does not
exist yet):

- **`manifest.webmanifest`**: `name` and `short_name` "Weaver", `id` and `start_url` and `scope`
  `/`, `display: standalone`, background and theme colours matching the light theme, and icons at
  192 and 512 pixels plus a maskable 512.
- **`icons/`**: `apple-touch-icon.png` (180 pixels, square, opaque: iOS rounds it), the manifest's
  PNGs, and an SVG favicon. The artwork is a placeholder: a white "W" on the app's indigo
  (`indigo-600`). Replacing it later is a file swap.
- **`sw.js`**: a hand-written service worker, plain JavaScript at a fixed address so its scope is
  the whole site. It has three jobs and no `fetch` handler:
  - on `install` and `activate`, take over at once (`skipWaiting`, `clients.claim`);
  - on `push`, show the notification the payload describes; if the payload can't be read, show a
    generic one in English (a push that shows nothing costs the subscription on Safari);
  - on `notificationclick`, close it and open its link in the app: focus an existing window and
    send it there, else open a new one. A link whose origin is not the worker's own is never
    opened: the tap opens the Feed on the worker's own origin instead (first written as "is
    ignored"; changed in review, since a `BASE_URL` that is not the address the phone installed
    from would make every tap do nothing).

`web/index.html` links the manifest and the icons, sets `theme-color`, and adds
`viewport-fit=cover` to the viewport tag. It sets no status-bar style: iOS then draws the status
bar itself with readable text, where the translucent style always uses white text, unreadable over
the light theme's white top bar.

The app registers `/sw.js` at start wherever service workers exist.

**Safe areas.** With `viewport-fit=cover` the page covers the whole screen and reports the areas
to keep clear through `env(safe-area-inset-*)`. All four are zero in a browser tab, so nothing
changes there.

- `--app-header-h` and `--app-footer-h` (`web/src/index.css`) each gain their inset, and the top
  bar and footer pad by it. Every sticky offset and `--app-fill-h` derive from those two
  variables, so they follow.
- The shell's side padding becomes the larger of today's value and the side inset (landscape puts
  the Dynamic Island at one side).
- Every element pinned to the bottom of the window keeps its controls above the bottom inset: the
  dock's `ScreenPanel`, the toast stack (`NotificationContext`), `Modal`, and the phone menu's
  overlay in `AppSidebar`. The builder sweeps `web/src` for others.

**Caching.** `docker/nginx.conf` gets exact-match locations (`=`) for `/sw.js` and
`/manifest.webmanifest` that send `Cache-Control: no-cache`, and a `^~ /icons/` location with a
one-day lifetime. Those two forms are the ones that take precedence over the regex location with
the one-year rule; a plain prefix location does not. An `add_header` inside a location drops the
server block's security headers (`X-Content-Type-Options`, `X-Frame-Options`, `Referrer-Policy`),
so each new location repeats them. The manifest is served as `application/manifest+json`.

### 2. Devices and keys

**Table `push_subscriptions`** (new migration): an ID, the user (deleted with the user), the
endpoint URL (unique), the two client keys (`p256dh`, `auth`), the browser's user-agent string,
and created and last-success times.

**Server keys.** One VAPID key pair for the instance, generated on first need and stored
encrypted with `crypto.Encryptor`. The API (which hands the public key to browsers) and the worker
(which signs) may both need it first, so creation is insert-if-absent followed by a read: both end
up with the same pair. No endpoint returns the private key, the admin settings list included.

**Routes**, all additive, signed-in, under the existing `/api/v1/user` group:

| Route | Does |
|---|---|
| `GET /api/v1/user/push` | Returns the public key |
| `POST /api/v1/user/push/subscriptions` | Stores this device's subscription (endpoint and keys). Upserts by endpoint: the same device again updates its keys and moves the row to the caller, since a device belongs to whoever is signed in on it |
| `DELETE /api/v1/user/push/subscriptions` | Removes the caller's subscription with the given endpoint |
| `POST /api/v1/user/push/test` | Sends the test notification to the caller's subscription with the given endpoint, synchronously, and reports the push service's answer |

Layering is the usual `handler → service → repository`: a push service owns subscriptions, keys
and sending, and both processes construct one.

**Endpoint rule.** A subscription's endpoint is accepted, and later sent to, only when it is an
`https` URL whose host is a known push service: `push.apple.com` and its subdomains,
`fcm.googleapis.com`, `updates.push.services.mozilla.com`, and `notify.windows.com` and its
subdomains. The check runs when a subscription is stored and again before each send, and the
sender follows no redirects. A refused host answers with an error key of its own, so a browser
whose push service is not on the list gets a message that says so. The list is a constructor
input, so a test can point the sender at a local receiver; it is not a setting.

A user holds at most 20 subscriptions; storing a 21st drops their oldest. The test route answers
at most once every 10 seconds per user, and 429 with a keyed error otherwise.

**Whose device it is.** A device's notifications belong to whoever is signed in on it:

- When the app starts with a signed-in user and the browser holds a subscription with permission
  granted, the app stores it again, wherever the user is (not only on the Preferences page). The
  upsert moves the row to that user, so a phone handed to someone else stops showing the previous
  user's notifications at the next sign-in. It also heals a row the server lost.
- Signing out removes the subscription from the server and the browser, best effort.
- A session that expires removes nothing: the phone keeps buzzing for its user, and a tap leads
  through the sign-in page to the item (see [Signing in again](#6-signing-in-again)).

### 3. Waits: what is due, and claimed once

A wait has a start time and a "told" mark. The check sends for a wait whose start is a minute old
and whose mark is empty, after claiming the mark in the same statement that reads it. The delay
(60 s) and the check's period (15 s) are named constants, not settings.

#### Sessions

`loom_sessions` gains two columns: `wait_since` (when the current wait began; null while not
waiting) and `wait_notified_at` (when the check claimed it; null until then).

`UpdateState` sets both in its one UPDATE, from the row's old values and the state being stored.
"Waits" is the Feed's predicate on group and verdict. `since` is loom's `since` for the session
(`loom.SessionState.Since`, an RFC 3339 string that `applyState` now passes down;
`model.LoomSessionState` gains the field), null when loom sent none or it does not parse. `start`
is the later of `since` and the row's previous `synced_at` (the last time Weaver tried to read the
session, when it did not wait; a failed read writes it too); without a `since` it is now. It is not
capped at now: a new wait is told from the one before by comparing `since` with `wait_since`, so a
`since` a little ahead of Weaver's clock is stored as it is, or the same wait stored twice would read
as two. A loom host whose clock runs ahead delays the buzz by that much. The floor matters when a session's verdict changes long after its status did: the minute
then counts from when it can first have waited, not from a `since` that is already old.

| Row before | State being stored | `wait_since` | `wait_notified_at` |
|---|---|---|---|
| any | does not wait | null | null |
| does not wait, or waits with no `wait_since` | waits | `start` | null |
| waits, with `wait_since` | waits, and `since` is null or not after `wait_since` | unchanged | unchanged |
| waits, with `wait_since` | waits, and `since` is after `wait_since` | `start` | null |

The last row is what tells a new wait from the one before when nobody saw the session working in
between: loom moves `since` whenever the session's status changes, so a later `since` on a session
that still waits is a new wait. If loom moves `since` during one unbroken wait, the user gets one
more notification a minute later; that is accepted. Because the statement reads the old row under
its own row lock, two callers storing the same change agree: the first starts the wait, the second
leaves it unchanged.

A session that goes from asking (`needs_you`) to finished (`your_turn`, `done`) with no change of
`since` is one wait and buzzes once. When the worker has been down, every wait that began
meanwhile is already a minute old when Weaver first sees it, and each buzzes at the next check.
When loom has been down, Weaver kept trying and each failed read moved `synced_at`, so those waits
buzz about a minute after loom answers again. They are real waits, and that burst is accepted.

An ended row is left alone, as today. `UpdateState` keeps its signature: `since` travels as a field
of the state it is given, so the test fakes of the interface the service declares still compile.

**The check** claims every due session in one statement and gets back what it needs to write the
notification: sessions that are on someone's Feed by `needsYouForUserQuery`'s rules (joined to the
item, project, namespace and the assignee's membership, for every user at once), with `wait_since`
at least a minute old and `wait_notified_at` null, set to now and returned with the assignee, the
item's key, number and title, the namespace, the group, the verdict and the wait reason. A wait is
claimed whether or not its assignee has a device, so turning a device on later brings no backlog.

A session that waits on an unassigned item is on nobody's Feed and is not claimed. If the item is
then assigned, the wait is already old and the new assignee is told at the next check.

**Migration backfill.** Every session waiting when the migration runs gets `wait_since` and
`wait_notified_at` set to now, so nothing already waiting buzzes on deploy.

#### Chat verdicts

`assistant_conversations` gains `attention_notified_at`. `clearAttentionQuery` (a turn starts) and
`setAttentionQuery` (a verdict lands) both null it. The wait's start is the stored `attention_at`.

The check claims, in one statement, the open item chats the Feed would list (the rules of
`ListOpenItemConversations`: an undeleted item, an undeleted agent) whose verdict is `needs_you`,
whose `attention_at` is at least a minute old and whose `attention_notified_at` is null, and gets
back the owner, the item and the agent's name and key. The owner must still be an active admin:
the assistant's routes are admin-only, and that list query does not check it because the route
does. It claims nothing while the `feature_assistant_waiting` setting is off, since the Feed shows
no verdict then.

The migration sets `attention_notified_at` to now on every row that already holds a verdict.

#### Chat approvals

The API process times these itself, in `AssistantService`.

- When an approval that is not auto-answered is requested on an item chat, a one-minute timer
  starts for that approval.
- When it fires, under the service's lock: if that approval is still pending and this stretch of
  pending approvals has not notified yet, mark the stretch notified and send to the chat's owner.
- The mark clears when the chat's pending list empties (the last approval resolved, the turn ended
  or crashed, the chat closed).

So a chat notifies once per stretch during which something is pending, when some approval in that
stretch has waited a minute. Two approvals ten seconds apart where the first is answered: the
first timer finds its approval gone and does nothing, the second sends. An API restart loses the
timers and the pending approvals together, as the Feed does.

The pending list is emptied in several places in `AssistantService` (an approval resolved, the
turn done, the turn crashed, a new turn started, the chat closed); the mark clears at each. The
service has a clock seam (`s.now`) but none for timers, so this adds one for the tests. When the
timer fires, the chat's owner is looked up and must still be an active admin.

General and temporary chats never notify: the Feed lists item chats only. Approvals notify whether
or not `feature_assistant_waiting` is on, as the Feed lists them either way.

#### The check as a task

A new `PeriodicTask` of its own in the worker, every 15 seconds, with a time budget, always
scheduled (it needs neither loom nor the assistant to be configured). It claims due sessions, then
due chat verdicts, then sends. Claiming before sending means a crash between the two loses that
buzz rather than repeating it: at most once, by choice.

### 4. Sending

`Notify(user, notification)` loads the user's subscriptions and, for each, checks the endpoint
rule, encrypts the payload for that device (RFC 8291, `aes128gcm`) and posts it with a VAPID
header, a 12-hour TTL and high urgency.

- **Payload.** JSON in the Declarative Web Push shape:
  `{"web_push": 8030, "notification": {"title", "body", "navigate", "tag"}}`. Safari 18.4 and
  later can show it by itself, so a service worker that fails there costs neither the
  notification nor the subscription; `sw.js` shows the same object there and in every other
  browser (WebKit's own advice for serving both).
  `tag` names the wait (the session or chat, and its start), so a repeat replaces instead of
  stacking where the browser honours tags.
- **VAPID subject.** `BASE_URL` when it is `https`; otherwise `https://` plus `BASE_URL`'s host,
  which only a desktop browser on `localhost` ever meets. Apple refuses a malformed subject.
- **Answers.** 2xx: record the success time. 404 or 410: the subscription is gone, delete it.
  429 or 5xx: retry twice with a short pause, then log and drop. Anything else (a 403 for a bad
  signature, say): log and keep the subscription, since it is more likely the server's fault than
  the device's. Each request has a 10-second timeout.
- **No queue.** Sending is a direct call in the process that decided to send: the worker for the
  check, the API for approvals and the test. No NATS event is added.

### 5. The Preferences section

- The public key is fetched when the section mounts, before any tap. The tap handler then calls
  `Notification.requestPermission()` first thing, so iOS still counts it as the user's gesture,
  then `pushManager.subscribe({userVisibleOnly: true, applicationServerKey})`, then stores the
  subscription.
- If the browser holds a subscription made with another server key (the database was restored,
  say), subscribing fails; the section unsubscribes and subscribes again.
- When the section mounts with a local subscription and granted permission, it stores the
  subscription again (the upsert makes this harmless), which heals a row the server lost.
- A test that answers "gone" drops the local subscription and shows Off.
- Every string is in `web/src/i18n/en.json` and each other locale file. The state logic is a pure
  module with unit tests; the section itself is covered by E2E.

### 6. Signing in again

A tap on a notification can find the app signed out: the sign-in token lasts `JWT_EXPIRY` (24
hours unless the instance sets otherwise). Opening a link while signed out already returns to it
after sign-in (`ProtectedRoute` adds `?next=`). An expired token does not: the API client's 401
handler (`web/src/api/client.ts`) sends the browser to `/login` with no return address. That
handler now carries the current path as `next`, with the same safe-path check the sign-in page
applies, so a tap after expiry ends on the item. This changes the desktop too, for the better.

Nothing else about sign-in changes. An instance whose users answer from a phone raises
`JWT_EXPIRY` (to `720h`, say) so the installed app is not signed out daily; the owner does that on
their own instance, and `MANUAL_INSTALL.md` says so.

### 7. Migration

One migration, made with `make migrate-new` after merging `main` (two branches can take the same
number): the new table, the two columns on `loom_sessions` and the one on
`assistant_conversations`, and the two backfills.

## Tests

- **Session wait rule**: the four rows of the table above, the `synced_at` floor, and two callers
  storing the same change, against a real Postgres (the `TestDB_` suite, `make test-db`). Every new or changed
  query goes through `scripts/pg-scratch.sh` first, with casts on bare parameters in `CASE`.
- **The check**: a due wait sends once; a second run sends nothing; a wait answered inside the
  minute sends nothing; a user with no device is claimed and sends nothing; the backfill leaves
  nothing due.
- **Chat approvals**: the cases above with an injected clock and timer.
- **Sender**: against a local HTTPS receiver: the headers (VAPID, `aes128gcm`, TTL, urgency), that
  the payload decrypts with the subscription's keys, deletion on 404 and 410, retry on 5xx, and a
  refused endpoint host.
- **Routes**: handler tests through a chi router that send the real requests: signed-out refused,
  a bad endpoint host refused with its own key, the upsert moving a device to the caller, the test
  route's answers and its limit.
- **Web**: unit tests for the state module and the key conversion; the `i18n completeness` suite.
- **E2E**: `/sw.js`, the manifest and an icon are served with the cache headers above; the
  Preferences section shows its states and a stubbed subscribe reaches the API and flips it to On;
  an expired token on a deep link ends on that link after sign-in;
  the existing phone-layout, sticky-chrome and scroll-fit specs stay green with the viewport and
  inset changes.

**What no test here can show:** an installed app on a real iPhone, a real push arriving, and the
layout under a real Dynamic Island. The owner checks those on the device after a deploy to the
HTTPS instance:

1. Add to Home Screen from Safari; the icon and name are right.
2. It opens full-screen; the top bar clears the island and the dock's reply box and the footer
   clear the home indicator, in both orientations and both themes.
3. Sign in with a password.
4. Preferences → Notifications → Turn on; iOS asks; Allow; the section shows On.
5. Send a test: it arrives within seconds, and a tap opens the app.
6. Start a session that asks something and leave it: one buzz about a minute later; the tap opens
   the item's Agent tab.
7. Answer the next question on the desktop within the minute: no buzz.
8. Answer one from the phone and lock it; when the agent asks again, it buzzes again.
9. Turn off: nothing more arrives.

## Docs

`README.md` (the feature), `MANUAL_INSTALL.md` (HTTPS is required, the worker and API need
outbound HTTPS to the push services, `BASE_URL` must be the address phones use, raising
`JWT_EXPIRY` for phone use, and how to install on an iPhone), `docs/ARCHITECTURE.md` (the tables, the wait rule, the check, the sender, the
service worker), `RELEASE_NOTES.md`, and a guide in `docs/claude/` with the traps found here
(listed in `docs/claude/INDEX.md`). Rules that earn a place in a `CLAUDE.md` go in with the work,
within each file's size budget; `api/CLAUDE.md` is near its limit, so prefer the guide.

## Decisions

**The owner's:**

- Notifications are what the installed app is for.
- Only the Feed notifies, for now.
- A buzz comes only when the entry still waits after about a minute.
- Sign-in length is the instance's `JWT_EXPIRY`, which the owner raises; no renewing sign-in.
- The owner signs in with a password; OAuth inside the installed app is out of scope.

**The designer's calls** (the owner left the how open; each can be overruled):

- Approach 1, and standard Web Push with server-generated keys.
- Chat approvals are timed in the API's memory, the other waits by the worker's check.
- One switch per device, in Preferences → Notifications; a Send a test button; no badge count.
- A tap opens the item's Agent tab or chat, not the Feed.
- A placeholder icon: a white "W" on indigo.
- The default status bar, and `viewport-fit=cover` with explicit insets.
- The Declarative Web Push payload shape.
- At most once: a crash between claim and send loses that buzz. No reminders.
- A device belongs to whoever is signed in on it; an expired session keeps its notifications.
- An expired session returns to the page it was on after sign-in.
- A burst after an outage is accepted.
- A static manifest that says "Weaver".
- The fixed values: 60 s delay, 15 s check, 12 h TTL, 100 and 200 character cuts, 20 devices.

## Left to the builder

- The Go Web Push library. It must do `aes128gcm` payload encryption and VAPID and return the push
  service's status. Candidates: `github.com/SherClockHolmes/webpush-go` and
  `github.com/marknefedov/go-webpush`; read each one's current docs before choosing.
- Where exactly the key pair is stored (a `system_settings` row like `smtp_config`, or a table of
  its own), given that no endpoint may return the private key.
- Names: the table's and columns' final names, the task's name, the route for delete (a body or a
  query parameter), the i18n keys.
- How the placeholder icons are produced. The PNGs are committed.
- Whether E2E can run a real service worker. The E2E stack serves the app at `http://web:80`,
  which is not a secure context, so `navigator.serviceWorker` is absent there unless Chromium is
  told to trust that origin. If it can't, E2E covers the unsupported state and the routes.
- Whether the pinned Chromium can fake safe-area insets for an E2E check; if not, the device
  checklist is the only check.
- If the declarative payload behaves worse than a plain one on the owner's iPhone, drop the
  `web_push` key; `sw.js` handles the same object.
- The order of work. A suggested one: the installable app; then devices, keys, the sender and the
  Preferences section with its test button, after which a real phone can be checked end to end;
  then session waits and the check; then chat verdicts; then chat approvals; then docs.
