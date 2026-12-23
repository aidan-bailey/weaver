/** The `ADEVT-23` form: a prefix and a number, or null. */
export function parseDisplayId(displayId: string): { key: string; number: number } | null {
  const m = /^([A-Za-z][A-Za-z0-9]*)-([1-9][0-9]*)$/.exec(displayId.trim())
  return m ? { key: m[1].toUpperCase(), number: Number(m[2]) } : null
}
