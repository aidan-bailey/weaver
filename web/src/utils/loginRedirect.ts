import { isSafeRedirectPath } from './safeRedirect'

/**
 * The login URL to send the browser to when its sign-in has expired: it
 * carries the current page as `next`, so signing in again ends where the
 * user was (a notification's deep link, for one). A page that is not a safe
 * same-origin path, or the home page, gets the bare `/login`; the login page
 * itself keeps the `next` it already has, so the redirect cannot nest.
 */
export function loginUrlFor(loc: { pathname: string; search: string; hash: string }): string {
  if (loc.pathname === '/login') return `/login${loc.search}`
  const target = `${loc.pathname}${loc.search}${loc.hash}`
  if (target === '/' || !isSafeRedirectPath(target)) return '/login'
  return `/login?next=${encodeURIComponent(target)}`
}
