import { describe, it, expect } from 'vitest'
import {
  HIGHLIGHT_MAX_LINES, languageForPath, parseHighlightedHtml, highlightTokens, shouldHighlight,
} from './highlight'

describe('languageForPath', () => {
  it('maps file names to registered languages', () => {
    expect(languageForPath('x/main.go')).toBe('go')
    expect(languageForPath('a.TSX')).toBe('typescript')
    expect(languageForPath('docker/Dockerfile.api')).toBe('dockerfile')
    expect(languageForPath('Makefile')).toBe('makefile')
    expect(languageForPath('flake.nix')).toBe('nix')
    expect(languageForPath('Cargo.toml')).toBe('ini')
    expect(languageForPath('LICENSE')).toBeNull()
  })

  it('matches names case-insensitively and by extension', () => {
    expect(languageForPath('GNUmakefile')).toBe('makefile')
    expect(languageForPath('rules.mk')).toBe('makefile')
    expect(languageForPath('app.dockerfile')).toBe('dockerfile')
    expect(languageForPath('dockerfile')).toBe('dockerfile')
    expect(languageForPath('a.YML')).toBe('yaml')
    expect(languageForPath('logo.svg')).toBe('xml')
    expect(languageForPath('x.patch')).toBe('diff')
    expect(languageForPath('run.zsh')).toBe('bash')
    expect(languageForPath('a.cjs')).toBe('javascript')
  })
})

describe('parseHighlightedHtml', () => {
  it('splits a multi-line span into one token per line and decodes entities', () => {
    expect(parseHighlightedHtml('<span class="hljs-comment">/* a\nb */</span>\nc &lt;d&gt; &amp;')).toEqual([
      [{ text: '/* a', className: 'hljs-comment' }],
      [{ text: 'b */', className: 'hljs-comment' }],
      [{ text: 'c <d> &', className: '' }],
    ])
  })

  it('joins the classes of nested spans, outer first', () => {
    expect(parseHighlightedHtml('<span class="hljs-a">x<span class="hljs-b">y</span></span>')).toEqual([
      [{ text: 'x', className: 'hljs-a' }, { text: 'y', className: 'hljs-a hljs-b' }],
    ])
  })

  it('adds no empty line for a trailing newline but keeps interior empty lines', () => {
    expect(parseHighlightedHtml('a\n')).toEqual([[{ text: 'a', className: '' }]])
    expect(parseHighlightedHtml('a\n\nb')).toEqual([
      [{ text: 'a', className: '' }], [], [{ text: 'b', className: '' }],
    ])
  })

  it('decodes quote entities', () => {
    expect(parseHighlightedHtml('&quot;a&#x27;')).toEqual([[{ text: '"a\'', className: '' }]])
  })
})

describe('highlightTokens', () => {
  it('splits plain content into one token per line', () => {
    expect(highlightTokens('a\nb\n', null)).toEqual([
      [{ text: 'a', className: '' }], [{ text: 'b', className: '' }],
    ])
    expect(highlightTokens('', null)).toEqual([])
  })

  it('highlightTokens keeps markup as text', () => {
    const input = '<img src=x onerror=alert(1)>'
    for (const lang of [null, 'xml']) {
      const line = highlightTokens(input, lang)[0]
      expect(line.map((t) => t.text).join('')).toBe(input)
    }
  })

  it('marks Go keywords', () => {
    const lines = highlightTokens('func a() {}\n', 'go')
    expect(lines).toHaveLength(1)
    expect(lines[0].some((t) => t.text === 'func' && t.className.includes('hljs-keyword'))).toBe(true)
  })

  it('renders plain above the line limit', () => {
    const content = Array.from({ length: HIGHLIGHT_MAX_LINES + 1 }, () => 'func').join('\n')
    const lines = highlightTokens(content, 'go')
    expect(lines).toHaveLength(HIGHLIGHT_MAX_LINES + 1)
    expect(lines.every((l) => l.every((t) => t.className === ''))).toBe(true)
  })

  it('renders plain above the byte limit', () => {
    const content = 'func ' + 'x'.repeat(200 * 1024)
    expect(highlightTokens(content, 'go')[0]).toEqual([{ text: content, className: '' }])
  })

  it('highlights a file of exactly the line limit ending in a newline, and not one line more', () => {
    const lines = (n: number, end: string) => Array.from({ length: n }, () => 'func').join('\n') + end
    const keywords = (content: string) =>
      highlightTokens(content, 'go').some((l) => l.some((t) => t.className.includes('hljs-keyword')))
    expect(keywords(lines(HIGHLIGHT_MAX_LINES, '\n'))).toBe(true)
    expect(keywords(lines(HIGHLIGHT_MAX_LINES + 1, '\n'))).toBe(false)
    expect(shouldHighlight(lines(HIGHLIGHT_MAX_LINES, '\n'))).toBe(true)
    expect(shouldHighlight(lines(HIGHLIGHT_MAX_LINES, ''))).toBe(true)
    expect(shouldHighlight(lines(HIGHLIGHT_MAX_LINES + 1, '\n'))).toBe(false)
    expect(shouldHighlight(lines(HIGHLIGHT_MAX_LINES + 1, ''))).toBe(false)
  })

  it('falls back to plain for an unregistered language', () => {
    expect(highlightTokens('func a', 'cobol')).toEqual([[{ text: 'func a', className: '' }]])
  })
})
