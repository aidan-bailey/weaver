/**
 * The in-app path for a link in an assistant reply, or null when it leads
 * elsewhere. A link is in the app when it is on the current origin, or on
 * Weaver's configured web URL (BASE_URL), which the assistant builds its links
 * from but which can differ from the origin the app is open on: the Vite dev
 * server, or a LAN address in front of a public URL.
 */
export function inAppPath(href: string | undefined, currentOrigin: string, webURL?: string): string | null {
  if (!href) return null
  let url: URL
  try {
    url = new URL(href, currentOrigin)
  } catch {
    return null
  }
  if (url.protocol !== 'http:' && url.protocol !== 'https:') return null
  const rest = url.search + url.hash
  if (url.origin === currentOrigin) return url.pathname + rest
  if (!webURL) return null
  let base: URL
  try {
    base = new URL(webURL)
  } catch {
    return null
  }
  if (url.origin !== base.origin) return null
  const prefix = base.pathname.replace(/\/+$/, '')
  if (prefix && url.pathname !== prefix && !url.pathname.startsWith(prefix + '/')) return null
  return (url.pathname.slice(prefix.length) || '/') + rest
}
