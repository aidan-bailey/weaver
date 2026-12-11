# HTML a session wrote

**Symptom:** the Agents workspace draws the brainstorm companion's page, and that page can call the API or any host from the viewer's browser, reach the app's own DOM, or run on the app's origin with the viewer's token. Or the page works for a session whose loom is older, but the session's row is ended the first time a viewer opens it.

**Cause:** the page is HTML an agent wrote, so it is untrusted, yet it runs in the viewer's browser beside a login token kept in `localStorage`. Three things break that isolation. A frame without `sandbox`, or with `allow-same-origin` or another token added to `allow-scripts`, runs the page on the app's origin; `allow-same-origin` with `allow-scripts` also lets the page remove its own sandbox. A blob or same-origin URL as its `src` is not itself the hole (a sandboxed frame without `allow-same-origin` is opaque even from a blob URL), but a blob URL can be opened outside the frame, in a new tab, where it runs on the app's origin with no sandbox and the token in `localStorage`. And a frame without the content policy: `sandbox="allow-scripts"` makes the frame opaque, so the page can't read `localStorage`, but it can still fetch the API or any host, open a WebSocket or post a form. An `srcdoc` frame inherits the app's own content policy, and the app's HTML doesn't set one, so inheriting means no limit. The limits therefore travel in a `<meta http-equiv="Content-Security-Policy">` tag put in front of the page.

The API side has a second trap. A relay of a loom route that an older loom lacks gets a 404, and `relayError` (`AgentSessionService`, `api/internal/service/agent_session.go`) reads a loom 404 as "the session is gone" and ends the row.

**Rule:** draw session-written HTML only through `mockupFrameProps` (`web/src/utils/agentMockup.ts`): `sandbox="allow-scripts"`, the page as `srcDoc` with `MOCKUP_CSP`'s tag in front, and `referrerPolicy="no-referrer"`. Never put it in the page's own DOM, and don't give the frame a URL. Relay a loom route that older looms lack with its own 404 handling, not `relayError`.

## Adding another view of session-written HTML

1. Build the frame's props with `mockupFrameProps`, never by hand.
2. If the page needs something the policy forbids (a connection, a form post), it doesn't get it; change `MOCKUP_CSP` and its pinned test in `web/src/utils/agentMockup.test.ts` only as a deliberate, reviewed widening.
3. Key the page's query with `agentMockupQueryKey`. Its root is `agent-mockup`, outside `projects` and outside `agentSessionQueryKey`. Under `projects` the broad invalidations (after every assistant turn, an item or sub-item edit, a repository change, a namespace reset) refetch every active query beneath them whatever its `staleTime`, and under the session key every agent mutation (send, answer, close) would; each refetch re-reads a page of up to 1 MiB, redraws the frame, and can swap a good frame for an error. The screen's file name and its change stamp are in the key, so a rewritten screen is a new entry, even two written in the same second.
4. Relay a loom route through its own service method that maps loom's 404 to a named error (`agent_mockup_unavailable`) and returns before `relayError`. A relay that goes through `relayError` ends the session's row on a loom that lacks the route.

## What the gates won't tell you

Lint, typecheck and a rendering test all pass with `allow-same-origin` added: the page still draws. Only a probe that runs inside the frame sees the difference. **Enforced** by `web/src/utils/agentMockup.test.ts` (the pinned policy, the prepended tag, the frame's props) and the sandbox test of `test/e2e/tests/workitems/agents-workspace-mockup.spec.ts`, whose page reports whether it can read storage, reach its parent, and fetch. For the relay, **Enforced** by `TestAgentSessionHandler_Mockup_Loom404LeavesTheSessionLive` (`api/internal/handler/agent_session_test.go`).
