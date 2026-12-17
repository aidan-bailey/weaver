# Turning on Web Push in the app (what no test here can check)

**Symptom:** on a real iPhone, Turn on notifications does nothing, or the permission prompt never shows, while every Vitest and E2E test is green.

**Cause:** the E2E stack's origin is not a secure context, so the suite stubs `navigator.serviceWorker`, `PushManager` and `Notification` (`stubPush` in `test/e2e/tests/preferences/push-device.spec.ts`). The stub grants permission whenever it is asked, wherever in the handler that happens, so it cannot see the one ordering iOS enforces: `Notification.requestPermission()` shows its prompt only while the call is still inside the tap that started it.

**Rule:**

- `turnOnPush` (`web/src/utils/pushDevice.ts`) calls `Notification.requestPermission()` as its first statement, before any `await` and before any other call. The server's public key is therefore fetched when the section mounts (`usePushConfig`), and the button stays disabled until it has loaded. Anything you add ahead of that call (a fetch, a `serviceWorker.ready`, a state read) can push it out of the tap.
- Show the iPhone's install text for any Apple mobile device outside the installed Home Screen app (`pushSectionState` in `web/src/utils/push.ts`), whatever the page exposes: push exists there only in the installed app.
- Signing out waits at most two seconds for `turnOffPush` and then signs out anyway (`AuthContext`), and `AppShell` awaits `logout` before it navigates to `/login`: while the user is still set, the login page sends them back.
- After a change here, check a real iPhone with the installed app: Turn on notifications shows the prompt, Send a test buzzes the phone, Turn off stops it.
