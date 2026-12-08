/**
 * namespacedKey puts a query key under a namespace's slug, for pages that read a namespace other
 * than the active one (the Feed, the Agents dock). Without a namespace it is the key itself, the
 * active namespace's key. It returns a new array either way.
 */
export function namespacedKey(key: readonly unknown[], namespace?: string): unknown[] {
  return namespace ? ['namespaces', namespace, ...key] : [...key]
}
