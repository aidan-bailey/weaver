// The fold of a long message: only its first lines show, until the reader opens it.

/** A message longer than this folds. */
export const FOLD_LINES = 12

export interface Fold {
  shown: string
  /** How many lines are folded away, 0 for none. */
  more: number
}

/** A text's lines. A newline at its end starts no line of its own. */
function linesOf(text: string): string[] {
  const lines = text.split('\n')
  if (lines[lines.length - 1] === '') lines.pop()
  return lines
}

export function foldLines(text: string, max: number): Fold {
  const lines = linesOf(text)
  if (lines.length <= max) return { shown: text, more: 0 }
  return { shown: lines.slice(0, max).join('\n'), more: lines.length - max }
}

/** Folds the texts of one message, whose lines count together: each text gets the lines the ones before it left. */
export function foldMessage(texts: string[], max: number): Fold[] {
  let left = max
  return texts.map((text) => {
    const fold = foldLines(text, left)
    left = Math.max(0, left - linesOf(text).length)
    return fold
  })
}
