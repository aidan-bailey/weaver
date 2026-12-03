// Syntax highlighting that returns tokens, never HTML, so the viewer renders
// plain React elements and needs no dangerouslySetInnerHTML.
import hljs from 'highlight.js/lib/core'
import bash from 'highlight.js/lib/languages/bash'
import css from 'highlight.js/lib/languages/css'
import diff from 'highlight.js/lib/languages/diff'
import dockerfile from 'highlight.js/lib/languages/dockerfile'
import go from 'highlight.js/lib/languages/go'
import ini from 'highlight.js/lib/languages/ini'
import javascript from 'highlight.js/lib/languages/javascript'
import json from 'highlight.js/lib/languages/json'
import makefile from 'highlight.js/lib/languages/makefile'
import markdown from 'highlight.js/lib/languages/markdown'
import nix from 'highlight.js/lib/languages/nix'
import python from 'highlight.js/lib/languages/python'
import rust from 'highlight.js/lib/languages/rust'
import sql from 'highlight.js/lib/languages/sql'
import typescript from 'highlight.js/lib/languages/typescript'
import xml from 'highlight.js/lib/languages/xml'
import yaml from 'highlight.js/lib/languages/yaml'

const LANGUAGES = { bash, css, diff, dockerfile, go, ini, javascript, json, makefile, markdown, nix, python, rust, sql, typescript, xml, yaml }
for (const [name, definition] of Object.entries(LANGUAGES)) hljs.registerLanguage(name, definition)

export const HIGHLIGHT_MAX_BYTES = 200 * 1024
export const HIGHLIGHT_MAX_LINES = 5000

/** A run of text; className is the space-joined hljs classes of every enclosing span, '' for plain. */
export interface HlToken { text: string; className: string }

const EXTENSIONS: Record<string, string> = {
  go: 'go',
  ts: 'typescript', tsx: 'typescript', mts: 'typescript', cts: 'typescript',
  js: 'javascript', jsx: 'javascript', mjs: 'javascript', cjs: 'javascript',
  json: 'json',
  yml: 'yaml', yaml: 'yaml',
  md: 'markdown', markdown: 'markdown',
  sh: 'bash', bash: 'bash', zsh: 'bash',
  sql: 'sql',
  py: 'python',
  rs: 'rust',
  css: 'css',
  html: 'xml', htm: 'xml', xml: 'xml', svg: 'xml',
  dockerfile: 'dockerfile',
  mk: 'makefile',
  nix: 'nix',
  toml: 'ini', ini: 'ini', cfg: 'ini',
  diff: 'diff', patch: 'diff',
}

/** The language for a file name; the name alone decides, with no content sniffing. */
export function languageForPath(path: string): string | null {
  const name = path.slice(path.lastIndexOf('/') + 1).toLowerCase()
  if (name === 'dockerfile' || name.startsWith('dockerfile.')) return 'dockerfile'
  if (name === 'makefile' || name === 'gnumakefile') return 'makefile'
  const dot = name.lastIndexOf('.')
  if (dot < 0) return null
  return EXTENSIONS[name.slice(dot + 1)] ?? null
}

const ENTITIES: Record<string, string> = { '&amp;': '&', '&lt;': '<', '&gt;': '>', '&quot;': '"', '&#x27;': "'" }
const decodeEntities = (s: string) => s.replace(/&(?:amp|lt|gt|quot|#x27);/g, (m) => ENTITIES[m])

/** Turns hljs output (only `<span class>`, `</span>` and five entities) into one token array per line. */
export function parseHighlightedHtml(html: string): HlToken[][] {
  const lines: HlToken[][] = [[]]
  const stack: string[] = []
  const tag = /<span class="([^"]*)">|<\/span>/g
  const addText = (raw: string) => {
    const pieces = decodeEntities(raw).split('\n')
    pieces.forEach((text, i) => {
      if (i > 0) lines.push([])
      if (text !== '') lines[lines.length - 1].push({ text, className: stack.join(' ') })
    })
  }
  let last = 0
  for (let m = tag.exec(html); m; m = tag.exec(html)) {
    addText(html.slice(last, m.index))
    if (m[1] !== undefined) stack.push(m[1])
    else stack.pop()
    last = tag.lastIndex
  }
  addText(html.slice(last))
  // A trailing newline ends the last line rather than starting an empty one.
  if (lines.length > 1 && lines[lines.length - 1].length === 0) lines.pop()
  else if (lines.length === 1 && lines[0].length === 0) lines.pop()
  return lines
}

function plainTokens(content: string): HlToken[][] {
  if (content === '') return []
  const lines = content.split('\n')
  if (lines[lines.length - 1] === '') lines.pop()
  return lines.map((text) => (text === '' ? [] : [{ text, className: '' }]))
}

/**
 * Whether content is small enough to highlight: within both limits, counting lines the way
 * highlightTokens produces them, so a trailing newline ends the last line instead of adding one.
 */
export function shouldHighlight(content: string): boolean {
  if (content.length > HIGHLIGHT_MAX_BYTES) return false
  let lines = content === '' || content.endsWith('\n') ? 0 : 1
  for (let i = content.indexOf('\n'); i >= 0; i = content.indexOf('\n', i + 1)) {
    if (++lines > HIGHLIGHT_MAX_LINES) return false
  }
  return true
}

/** One token array per line; plain (one token, className '') above the limits or with no registered language. */
export function highlightTokens(content: string, language: string | null): HlToken[][] {
  if (language === null || !hljs.getLanguage(language) || !shouldHighlight(content)) return plainTokens(content)
  const html = hljs.highlight(content, { language, ignoreIllegals: true }).value
  return parseHighlightedHtml(html)
}
