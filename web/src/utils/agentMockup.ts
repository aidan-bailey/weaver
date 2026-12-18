import type { AgentSessionView } from '@/api/agentSessions'
import type { Mockup } from '@/api/loomTypes'
import { isLive } from '@/utils/agentSession'
import { namespacedKey } from '@/utils/namespacedKey'

/**
 * The brainstorm companion's mockup: an HTML page a session wrote, drawn in a sandboxed iframe.
 * Session-written HTML is drawn only through mockupFrameProps; never put it in the page's own DOM or
 * give the frame more than it grants. See docs/claude/session-written-html.md.
 */

/**
 * The content policy the page runs under. Scripts and styles may be inline or from https; images and
 * fonts may be data: or https; nothing may connect out, submit a form, or rebase its URLs.
 */
export const MOCKUP_CSP =
  "default-src 'none'; script-src 'unsafe-inline' https:; style-src 'unsafe-inline' https:; img-src data: https:; font-src data: https:; connect-src 'none'; form-action 'none'; base-uri 'none'"

/** mockupSrcdoc is the page with the policy's meta tag in front of it; the page itself is untouched. */
export function mockupSrcdoc(html: string): string {
  return `<meta http-equiv="Content-Security-Policy" content="${MOCKUP_CSP}">${html}`
}

/** mockupFrameProps are the iframe's props: scripts allowed, no same-origin, no referrer. */
export function mockupFrameProps(html: string): { sandbox: 'allow-scripts'; srcDoc: string; referrerPolicy: 'no-referrer' } {
  return { sandbox: 'allow-scripts', srcDoc: mockupSrcdoc(html), referrerPolicy: 'no-referrer' }
}

/**
 * agentMockupQueryKey is the key of one screen's page. It is rooted outside `projects` and outside the session
 * view's key: the broad invalidations under `projects` (after an assistant turn, an item edit, a namespace reset)
 * refetch every active query beneath them whatever its stale time, and a refetch can swap a good frame for an
 * error. The screen's file name and its change stamp are in the key, so a rewritten screen is a new entry.
 */
export function agentMockupQueryKey(projectKey: string, itemNumber: number, screen: string, changed: string, namespace?: string): unknown[] {
  return namespacedKey(['agent-mockup', projectKey, itemNumber, screen, changed], namespace)
}

/** mockupOf is the mockup of a live session's view, or null when there is none to show. */
export function mockupOf(view: AgentSessionView | null | undefined): Mockup | null {
  if (!view || !isLive(view.session)) return null
  const mockup = view.loom?.mockup
  return mockup && mockup.screen ? mockup : null
}

/** What the Mockup tab's body draws: a spinner, the read's error, or the page in its frame. */
export type MockupBodyState = 'spinner' | 'error' | 'frame'

/**
 * mockupBodyState picks the body from the page's query. A read that runs with no page, or after an error, spins; a
 * failed read shows its error; a read page shows its frame, through a background read too. A query with neither a
 * page nor an error (paused while the browser is offline) spins as well, so the body is never left empty.
 */
export function mockupBodyState({ data, error, isFetching }: { data: unknown; error: unknown; isFetching: boolean }): MockupBodyState {
  if (isFetching && (!data || error)) return 'spinner'
  if (error) return 'error'
  if (data) return 'frame'
  return 'spinner'
}
