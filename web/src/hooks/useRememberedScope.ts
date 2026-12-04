import { useMemo, useSyncExternalStore } from 'react'
import { parseStoredScope, sameScope, serializeScope } from '@/utils/scope'
import type { Scope } from '@/utils/scope'

/**
 * The last scope the user was in, kept across pages and reloads. The URL is
 * the source of truth: `NamespaceGuard` writes whatever scoped URL renders,
 * and `useScope` reads this only on pages whose URL carries no scope.
 *
 * Imports nothing but React and the pure scope module, so `NamespaceContext`
 * can clear it on sign-out without an import cycle through `useScope`.
 */
const SCOPE_KEY = 'weaver_scope'
/** Read for a first value only: the namespace the app remembered before this key existed. */
const LEGACY_NAMESPACE_KEY = 'weaver_namespace'

const listeners = new Set<() => void>()

function emit() {
  listeners.forEach((l) => l())
}

function subscribe(callback: () => void) {
  listeners.add(callback)
  return () => {
    listeners.delete(callback)
  }
}

// The snapshot is the raw string, a stable primitive: useSyncExternalStore
// compares snapshots with Object.is, so returning a freshly parsed object
// would re-render forever.
function getSnapshot(): string | null {
  return localStorage.getItem(SCOPE_KEY)
}

function getServerSnapshot(): string | null {
  return null
}

function fromRaw(raw: string | null): Scope {
  return parseStoredScope(raw) ?? { namespace: localStorage.getItem(LEGACY_NAMESPACE_KEY) || 'default', projectKey: null }
}

/** The remembered scope; with none stored, the remembered namespace with Project All. */
export function getRememberedScope(): Scope {
  return fromRaw(getSnapshot())
}

/** Store `scope` and notify subscribers, if it differs from what is stored. */
export function rememberScope(scope: Scope): void {
  const stored = parseStoredScope(getSnapshot())
  if (stored && sameScope(stored, scope)) return
  localStorage.setItem(SCOPE_KEY, serializeScope(scope))
  emit()
}

/** Forget the remembered scope (on sign-out) and notify subscribers. */
export function clearRememberedScope(): void {
  localStorage.removeItem(SCOPE_KEY)
  emit()
}

/** The remembered scope, re-rendering whenever it changes. */
export function useRememberedScope(): Scope {
  const raw = useSyncExternalStore(subscribe, getSnapshot, getServerSnapshot)
  return useMemo(() => fromRaw(raw), [raw])
}
