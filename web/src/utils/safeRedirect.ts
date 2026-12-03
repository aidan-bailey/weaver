// Characters a browser's URL parser treats specially in a path:
// - `\` is read as `/` in http(s) URLs, so `/\evil.com` becomes `//evil.com`.
// - Tab, LF and CR are stripped, so `/\t/evil.com` becomes `//evil.com`.
// The rest of the C0 range, DEL and the C1 range have no place in an
// in-app path either, so they are rejected outright.
// eslint-disable-next-line no-control-regex
const UNSAFE_CHARS = /[\\\u0000-\u001f\u007f-\u009f]/

/**
 * Reports whether `next` is safe to redirect to after login: a same-origin
 * absolute path such as `/d/projects/WEB/items/1`. It rejects anything a
 * browser could resolve to another origin, such as `//evil.com`,
 * `/\evil.com`, `https://evil.com` or a path with a control character.
 */
export function isSafeRedirectPath(next: string | null | undefined): next is string {
  if (!next) return false
  if (!next.startsWith('/') || next.startsWith('//')) return false
  return !UNSAFE_CHARS.test(next)
}
