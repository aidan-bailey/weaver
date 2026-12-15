/** The complexity levels a work item can carry, easiest first. */
export const COMPLEXITIES = ['low', 'medium', 'high', 'xhigh'] as const

export type Complexity = typeof COMPLEXITIES[number]

/** The list filter's value for "complexity not set". */
export const COMPLEXITY_NONE = 'none'

export function isComplexity(v: unknown): v is Complexity {
  return typeof v === 'string' && (COMPLEXITIES as readonly string[]).includes(v)
}

/**
 * Cleans a complexity filter read from a URL or a saved search: keeps the
 * levels and `none`, first occurrence only, in input order. A stale or
 * hand-edited value the API would reject with 400 is dropped. Returns
 * undefined when nothing survives.
 */
export function parseComplexityFilter(values: readonly string[] | null | undefined): string[] | undefined {
  if (!values) return undefined
  const kept: string[] = []
  for (const v of values) {
    if ((isComplexity(v) || v === COMPLEXITY_NONE) && !kept.includes(v)) kept.push(v)
  }
  return kept.length > 0 ? kept : undefined
}
