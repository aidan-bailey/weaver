# HTML a session wrote

**Symptom:** the Agents workspace draws the brainstorm companion's page, and that page can read the viewer's token, call the API as them, or reach the app's own DOM. Or the page works for a session whose loom is older, but the session's row is ended the first time a viewer opens it.

**Cause:** the page is HTML an agent wrote, so it is untrusted, yet it runs in the viewer's browser beside a login token kept in `localStorage`. Three things hand it that token: a frame without `sandbox`, or with `allow-same-origin` or any other token added to `allow-scripts`; a blob or same-origin URL as its `src`, which the browser gives the app's origin whatever the sandbox says about scripts; and a frame without the content policy. An `srcdoc` frame inherits the app's own content policy, and the app's HTML doesn't set one, so inheriting means no limit. The limits therefore travel in a `<meta http-equiv="Content-Security-Policy">` tag put in front of the page.

The API side has a second trap. A relay of a loom route that an older loom lacks gets a 404, and `relayError` (`AgentSessionService`, `api/internal/service/agent_session.go`) reads a loom 404 as "the session is gone" and ends the row.

**Rule:** draw session-written HTML only through `mockupFrameProps` (`web/src/utils/agentMockup.ts`): `sandbox="allow-scripts"`, the page as `srcDoc` with `MOCKUP_CSP`'s tag in front, and `referrerPolicy="no-referrer"`. Never put it in the page's own DOM, and don't give the frame a URL. Relay a loom route that older looms lack with its own 404 handling, not `relayError`.

## Adding another view of session-written HTML

1. Build the frame's props with `mockupFrameProps`, never by hand.
2. If the page needs something the policy forbids (a connection, a form post), it doesn't get it; change `MOCKUP_CSP` and its pinned test in `web/src/utils/agentMockup.test.ts` only as a deliberate, reviewed widening.
3. Key the page's query with `agentMockupQueryKey`. It sits beside `agentSessionQueryKey`, not under it, because every agent mutation (send, answer, close) invalidates that prefix, and each one would refetch the page and redraw the frame. The screen's change stamp is in the key, so a rewritten screen is a new entry.
4. Relay a loom route through its own service method that maps loom's 404 to a named error (`agent_mockup_unavailable`) and returns before `relayError`. A relay that goes through `relayError` ends the session's row on a loom that lacks the route.

## What the gates won't tell you

Lint, typecheck and a rendering test all pass with `allow-same-origin` added: the page still draws. Only a probe that runs inside the frame sees the difference. **Enforced** by `web/src/utils/agentMockup.test.ts` (the pinned policy, the prepended tag, the frame's props) and the sandbox test of `test/e2e/tests/workitems/agents-workspace-mockup.spec.ts`, whose page reports whether it can read storage, reach its parent, and fetch. For the relay, **Enforced** by `TestAgentSessionHandler_Mockup_Loom404LeavesTheSessionLive` (`api/internal/handler/agent_session_test.go`).
