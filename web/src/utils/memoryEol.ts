/**
 * Line endings of a memory file's text. A browser textarea reports every line break as LF, so
 * editing a CRLF file would rewrite each of its lines. The editor works on LF text and these
 * helpers convert at the edges: `toEditorText` when an edit starts, `toStoredText` for anything
 * that leaves the editor (Save, the review diff, the dirty check, the size check).
 */

/**
 * Whether the text's line endings are CRLF throughout: it has at least one line break and every
 * one is CRLF. A mixed text is not, and is left as it is rather than made uniform.
 */
export function usesCrlf(text: string): boolean {
  const breaks = text.match(/\n/g)?.length ?? 0
  if (breaks === 0) return false
  return (text.match(/\r\n/g)?.length ?? 0) === breaks
}

/** The stored text as the textarea holds it: LF line breaks when the file is CRLF, else as it is. */
export function toEditorText(stored: string, crlf: boolean): string {
  return crlf ? stored.replace(/\r\n/g, '\n') : stored
}

/** The editor's text as it is stored: CRLF line breaks when the file is CRLF, else as it is. */
export function toStoredText(draft: string, crlf: boolean): string {
  return crlf ? draft.replace(/\r?\n/g, '\r\n') : draft
}
