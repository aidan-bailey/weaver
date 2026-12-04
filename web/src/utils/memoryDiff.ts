import { diffLines } from 'diff'

export type DiffLine = { kind: 'add' | 'del' | 'same'; text: string; oldNo: number | null; newNo: number | null }
export type DiffBlock = { kind: 'lines'; lines: DiffLine[] } | { kind: 'collapsed'; lines: DiffLine[] }

/** The lines of a diff chunk, each without the carriage return a CRLF text leaves at its end. */
function splitLines(value: string): string[] {
  const parts = value.split('\n')
  if (parts[parts.length - 1] === '') parts.pop()
  return parts.map((line) => (line.endsWith('\r') ? line.slice(0, -1) : line))
}

function lineDiff(oldText: string, newText: string): DiffLine[] {
  const out: DiffLine[] = []
  let oldNo = 1
  let newNo = 1
  for (const change of diffLines(oldText, newText)) {
    for (const text of splitLines(change.value)) {
      if (change.added) out.push({ kind: 'add', text, oldNo: null, newNo: newNo++ })
      else if (change.removed) out.push({ kind: 'del', text, oldNo: oldNo++, newNo: null })
      else out.push({ kind: 'same', text, oldNo: oldNo++, newNo: newNo++ })
    }
  }
  return out
}

/**
 * Line diff of two texts as display blocks. Unchanged runs longer than the context keep
 * `context` lines beside each change and fold the rest into `collapsed` blocks (all of the
 * far part of a leading or trailing run; the middle of an interior run over 2*context), so
 * no line is dropped. Identical texts give no blocks.
 */
export function diffMemory(oldText: string, newText: string, context = 3): DiffBlock[] {
  const lines = lineDiff(oldText, newText)
  if (!lines.some((l) => l.kind !== 'same')) return []

  const blocks: DiffBlock[] = []
  const pushLines = (ls: DiffLine[]) => {
    if (ls.length === 0) return
    const last = blocks[blocks.length - 1]
    if (last?.kind === 'lines') last.lines.push(...ls)
    else blocks.push({ kind: 'lines', lines: [...ls] })
  }
  const pushCollapsed = (ls: DiffLine[]) => {
    if (ls.length > 0) blocks.push({ kind: 'collapsed', lines: ls })
  }

  let i = 0
  while (i < lines.length) {
    if (lines[i].kind !== 'same') {
      pushLines([lines[i]])
      i++
      continue
    }
    let j = i
    while (j < lines.length && lines[j].kind === 'same') j++
    const run = lines.slice(i, j)
    if (i === 0) {
      const keep = Math.min(context, run.length)
      pushCollapsed(run.slice(0, run.length - keep))
      pushLines(run.slice(run.length - keep))
    } else if (j === lines.length) {
      const keep = Math.min(context, run.length)
      pushLines(run.slice(0, keep))
      pushCollapsed(run.slice(keep))
    } else if (run.length > 2 * context) {
      pushLines(run.slice(0, context))
      pushCollapsed(run.slice(context, run.length - context))
      pushLines(run.slice(run.length - context))
    } else {
      pushLines(run)
    }
    i = j
  }
  return blocks
}

/** Lines added and removed across the blocks. */
export function diffStats(blocks: DiffBlock[]): { added: number; removed: number } {
  let added = 0
  let removed = 0
  for (const block of blocks) {
    for (const line of block.lines) {
      if (line.kind === 'add') added++
      else if (line.kind === 'del') removed++
    }
  }
  return { added, removed }
}
