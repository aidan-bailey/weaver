import type { FlowSummary, Session } from '@/api/loomTypes'
import { namespacedKey } from '@/utils/namespacedKey'

/**
 * The documents of an agent session: the design (spec) and plan of each of its loom flows. Pure and
 * client-free, so a Vitest suite can import it.
 */

export type DocumentKind = 'design' | 'plan'

export interface SessionDocument {
  kind: DocumentKind
  path: string
  title: string
  updated: string
  /** The flow's plan path, which loom reads either of the flow's documents through. */
  flowPlan: string
  /** Which of the flow's documents this is. */
  doc: 'spec' | 'plan'
}

const text = (v: unknown): string => (typeof v === 'string' ? v : '')

/**
 * sessionDocuments are the documents a session's flows hold, in loom's order. A flow with an `unreadable`
 * reason holds none; a non-empty `spec` is a design; a non-empty `plan` is a plan unless the flow is still in
 * the design stage. A (kind, path) already seen is skipped, so a spec two flows share counts once, from the
 * first. The Go side's sessionDocuments applies the same rule.
 */
export function sessionDocuments(loom: Session | null | undefined): SessionDocument[] {
  const flows: unknown = loom?.flows
  if (!Array.isArray(flows)) return []
  const seen = new Set<string>()
  const docs: SessionDocument[] = []
  for (const entry of flows as unknown[]) {
    if (typeof entry !== 'object' || entry === null || Array.isArray(entry)) continue
    const f = entry as Partial<FlowSummary>
    if (text(f.unreadable) !== '') continue
    const title = text(f.title)
    const updated = text(f.updated)
    const flowPlan = text(f.plan)
    const add = (kind: DocumentKind, path: string, doc: 'spec' | 'plan') => {
      const id = `${kind}\0${path}`
      if (seen.has(id)) return
      seen.add(id)
      docs.push({ kind, path, title, updated, flowPlan, doc })
    }
    const spec = text(f.spec)
    if (spec !== '') add('design', spec, 'spec')
    if (f.stage !== 'design' && flowPlan !== '') add('plan', flowPlan, 'plan')
  }
  return docs
}

/** The documents of one kind, newest `updated` first, then by path. */
export function documentsOfKind(docs: SessionDocument[], kind: DocumentKind): SessionDocument[] {
  const cmp = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0)
  return docs.filter((d) => d.kind === kind).sort((a, b) => cmp(b.updated, a.updated) || cmp(a.path, b.path))
}

/**
 * The prefix of every live-document key of one kind. Like the mockup's key it is rooted outside `projects` and
 * outside the session view's key, so the broad invalidations under those never refetch a document.
 */
export function agentDocumentKindKey(projectKey: string, itemNumber: number, kind: DocumentKind, namespace?: string): unknown[] {
  return namespacedKey(['agent-document', projectKey, itemNumber, kind], namespace)
}

/** The key of one live document: its kind's key, then its path and its change stamp, so a rewrite is a new entry. */
export function agentDocumentQueryKey(projectKey: string, itemNumber: number, doc: SessionDocument, namespace?: string): unknown[] {
  return [...agentDocumentKindKey(projectKey, itemNumber, doc.kind, namespace), doc.path, doc.updated]
}

/** The key of one stored document, rooted outside `projects` for the same reason. */
export function storedDocumentQueryKey(documentId: string, updatedAt: string, namespace?: string): unknown[] {
  return namespacedKey(['agent-stored-document', documentId, updatedAt], namespace)
}

/** The last segment of a path. */
export function fileName(path: string): string {
  return path.slice(path.lastIndexOf('/') + 1)
}

/**
 * The option text of a document in a picker: its file name, or its full path when another of the paths shares that
 * file name, so two documents of a kind never read alike. `paths` are the picker's paths, this one included.
 */
export function documentLabel(path: string, paths: readonly string[]): string {
  const name = fileName(path)
  return paths.filter((p) => fileName(p) === name).length > 1 ? path : name
}

/**
 * Whether two document query keys (`agentDocumentQueryKey`'s or `storedDocumentQueryKey`'s) are for the same
 * document, whatever its change stamp, which is the key's last element. A query's `placeholderData` uses it to keep
 * the previous copy of a document on screen while its newer copy loads, and never another document's text.
 */
export function sameDocumentKey(prev: readonly unknown[] | undefined, next: readonly unknown[]): boolean {
  if (!prev || prev.length !== next.length || next.length === 0) return false
  return prev.slice(0, -1).every((part, i) => part === next[i])
}
