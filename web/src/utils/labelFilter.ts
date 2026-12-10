import type { Label } from '@/api/labelTypes'
import { qualifiedLabelName } from './labels'

/** The three label lists of a work item filter: every label of `labels_all`, at least one of `labels_any`, none of `labels_none`. Each entry is a label id or name. */
export interface LabelFilterLists {
  labels_all?: string[]
  labels_any?: string[]
  labels_none?: string[]
}

export type LabelRowState = 'off' | 'include' | 'exclude'
/** `mixed`: both an all and an any list are present, which the control cannot produce but a URL can. */
export type LabelFilterMode = 'all' | 'any' | 'mixed'

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i

/** True when the entry is shaped like a label id, as opposed to a label name. */
export function isUuidShaped(entry: string): boolean {
  return UUID.test(entry)
}

/** The lists with an empty one left out, not kept as `[]`. */
function compact(all: string[], any: string[], none: string[]): LabelFilterLists {
  const out: LabelFilterLists = {}
  if (all.length) out.labels_all = all
  if (any.length) out.labels_any = any
  if (none.length) out.labels_none = none
  return out
}

function unique(entries: string[]): string[] {
  return [...new Set(entries)]
}

export function labelRowState(lists: LabelFilterLists, id: string): LabelRowState {
  if (lists.labels_all?.includes(id) || lists.labels_any?.includes(id)) return 'include'
  if (lists.labels_none?.includes(id)) return 'exclude'
  return 'off'
}

function hasIncludes(lists: LabelFilterLists): boolean {
  return !!(lists.labels_all?.length || lists.labels_any?.length)
}

/** `all` when no label is included. */
export function labelFilterMode(lists: LabelFilterLists): LabelFilterMode {
  const all = !!lists.labels_all?.length
  const any = !!lists.labels_any?.length
  if (all && any) return 'mixed'
  return any ? 'any' : 'all'
}

/** off → include → exclude → off. An include goes to the any list in mode `any`, else to the all list. */
export function cycleLabel(lists: LabelFilterLists, id: string): LabelFilterLists {
  const all = lists.labels_all ?? []
  const any = lists.labels_any ?? []
  const none = lists.labels_none ?? []
  switch (labelRowState(lists, id)) {
    case 'off':
      return labelFilterMode(lists) === 'any'
        ? compact(all, [...any, id], none)
        : compact([...all, id], any, none)
    case 'include':
      return compact(all.filter((e) => e !== id), any.filter((e) => e !== id), unique([...none, id]))
    case 'exclude':
      return compact(all, any, none.filter((e) => e !== id))
  }
}

/** Moves every included entry to the list of `mode`, merging without duplicates. */
export function setLabelFilterMode(lists: LabelFilterLists, mode: 'all' | 'any'): LabelFilterLists {
  const included = unique([...(lists.labels_all ?? []), ...(lists.labels_any ?? [])])
  const none = lists.labels_none ?? []
  return mode === 'any' ? compact([], included, none) : compact(included, [], none)
}

/** Drops the UUID-shaped entries that are not among `knownIds`; keeps names, which the API resolves itself. */
export function pruneLabelFilter(lists: LabelFilterLists, knownIds: ReadonlySet<string>): LabelFilterLists {
  const keep = (entries: string[] | undefined) => (entries ?? []).filter((e) => !isUuidShaped(e) || knownIds.has(e))
  return compact(keep(lists.labels_all), keep(lists.labels_any), keep(lists.labels_none))
}

export function labelFilterCount(lists: LabelFilterLists): number {
  return (lists.labels_all?.length ?? 0) + (lists.labels_any?.length ?? 0) + (lists.labels_none?.length ?? 0)
}

/** `filter` with its three label lists replaced by `lists`; a list `lists` lacks is unset. */
export function setLabelLists<T extends LabelFilterLists>(filter: T, lists: LabelFilterLists): T {
  return { ...filter, labels_all: lists.labels_all, labels_any: lists.labels_any, labels_none: lists.labels_none }
}

export function clearLabelFilter<T extends LabelFilterLists>(filter: T): T {
  const next = { ...filter }
  delete next.labels_all
  delete next.labels_any
  delete next.labels_none
  return next
}

/** The label a filter entry (an id, or a name in the form the API accepts: bare, or `repo/name` for a repository label) refers to, for drawing its chip. */
export function findFilterLabel(labels: Label[], entry: string): Label | undefined {
  const byId = labels.find((l) => l.id === entry)
  if (byId) return byId
  const wanted = entry.toLowerCase()
  return labels.find((l) => qualifiedLabelName(l).toLowerCase() === wanted)
}

/**
 * Whether the active filter's summary is drawn: on a page that passes the project's labels (the list
 * and board), whenever an entry is active, even with no label to match it, so a stale id from a URL
 * can always be seen and removed. A page that passes none (queue, watchlist) never shows one.
 */
export function showLabelFilterSummary(pageHasLabels: boolean, lists: LabelFilterLists): boolean {
  return pageHasLabels && labelFilterCount(lists) > 0
}

/**
 * The all/any mode to keep for the next include: the lists' own while something is included (a mixed
 * filter counts as `all`, where the next include goes), else `previous`, so removing the last included
 * label does not reset a user who chose `any`.
 */
export function rememberedLabelMode(lists: LabelFilterLists, previous: 'all' | 'any'): 'all' | 'any' {
  if (!hasIncludes(lists)) return previous
  return labelFilterMode(lists) === 'any' ? 'any' : 'all'
}

/** The mode the Match switch shows: the lists' while something is included (`mixed` checks neither radio), else the remembered one. */
export function labelMatchMode(lists: LabelFilterLists, remembered: 'all' | 'any'): LabelFilterMode {
  return hasIncludes(lists) ? labelFilterMode(lists) : remembered
}
