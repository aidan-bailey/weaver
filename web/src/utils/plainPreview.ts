/** More than a card's one line can show, so a preview never reads or draws a whole long description. */
const MAX_SOURCE = 2000
const MAX_LENGTH = 300

const FENCED_CODE = /^[ \t]*(`{3,}|~{3,}).*\n([\s\S]*?)(?:^[ \t]*\1.*$|(?![\s\S]))/gm
const ESCAPE_OR_CODE_SPAN = /\\([!-/:-@[-`{-~])|(`+)([^\uE000]+?)\2(?!`)/g
const BLOCK_MARKERS = /^(?:\s*(?:>|[-*+](?=\s|$)|#{1,6}(?=\s|$)))+\s*/
const TASK_BOX = /^\[[ xX]\]\s+/
/** A thematic break, a heading's underline or a table's delimiter row. */
const RULE_LINE = /^\s*(?:([-*_])(?:\s*\1){2,}|=+|\|?\s*:?-+:?\s*(?:\|\s*:?-+:?\s*)*\|?)\s*$/
const TABLE_ROW = /^\s*\|.*\|\s*$/

/** A Markdown text's words on one line, without its markup: for a preview that isn't rendered as Markdown. */
export function plainPreview(markdown: string): string {
  // Code and escaped characters are literal, so they sit out the steps that drop markup.
  const literals: string[] = []
  const setAside = (text: string) => `\uE000${literals.push(text) - 1}\uE000`

  const text = markdown
    .slice(0, MAX_SOURCE)
    .replace(/\r\n?/g, '\n')
    .replace(FENCED_CODE, (_match, _fence: string, code: string) => setAside(code))
    .replace(ESCAPE_OR_CODE_SPAN, (_match, escaped: string | undefined, _ticks: string | undefined, code: string | undefined) => setAside(escaped ?? code ?? ''))
    .split('\n')
    .map((line) => line.replace(BLOCK_MARKERS, '').replace(TASK_BOX, ''))
    .filter((line) => !RULE_LINE.test(line))
    .map((line) => (TABLE_ROW.test(line) ? line.replace(/\|/g, ' ') : line))
    .join(' ')
    // Images before links: a link's text can be an image.
    .replace(/!\[([^[\]]*)\]\((?:[^()]|\([^()]*\))*\)/g, '$1')
    .replace(/\[([^[\]]*)\]\((?:[^()]|\([^()]*\))*\)/g, '$1')
    .replace(/<((?:https?:\/\/|mailto:)[^\s<>]+)>/g, '$1')
    .replace(/\*\*(\S(?:.*?\S)?)\*\*/g, '$1')
    .replace(/\*(\S(?:.*?\S)?)\*/g, '$1')
    .replace(/~~(\S(?:.*?\S)?)~~/g, '$1')
    // An underscore inside a word (snake_case) is no emphasis.
    .replace(/(^|[^\p{L}\p{N}_])__(\S(?:.*?\S)?)__(?![\p{L}\p{N}_])/gu, '$1$2')
    .replace(/(^|[^\p{L}\p{N}_])_(\S(?:.*?\S)?)_(?![\p{L}\p{N}_])/gu, '$1$2')
    .replace(/\uE000(\d+)\uE000/g, (match, index: string) => literals[Number(index)] ?? match)
    .replace(/\s+/g, ' ')
    .trim()

  return text.length > MAX_LENGTH ? `${text.slice(0, MAX_LENGTH).trimEnd()}…` : text
}
