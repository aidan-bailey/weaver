import { describe, it, expect } from 'vitest'
import { diffMemory, diffStats, type DiffBlock } from './memoryDiff'

const numbered = (n: number, replace?: Record<number, string>) =>
  Array.from({ length: n }, (_, i) => replace?.[i + 1] ?? `line${i + 1}`).join('\n') + '\n'

const allLines = (blocks: DiffBlock[]) => blocks.flatMap((b) => b.lines)

describe('diffMemory', () => {
  it('returns no blocks for identical text', () => {
    expect(diffMemory('a\nb\n', 'a\nb\n')).toEqual([])
    expect(diffMemory('', '')).toEqual([])
  })

  it('reports a changed line with old and new line numbers', () => {
    const blocks = diffMemory('a\nb\nc\n', 'a\nB\nc\n')
    expect(blocks).toHaveLength(1)
    expect(blocks[0].kind).toBe('lines')
    expect(blocks[0].lines).toEqual([
      { kind: 'same', text: 'a', oldNo: 1, newNo: 1 },
      { kind: 'del', text: 'b', oldNo: 2, newNo: null },
      { kind: 'add', text: 'B', oldNo: null, newNo: 2 },
      { kind: 'same', text: 'c', oldNo: 3, newNo: 3 },
    ])
  })

  it('collapses the far part of leading and trailing runs, keeping context beside the change', () => {
    const blocks = diffMemory(numbered(20), numbered(20, { 10: 'CHANGED' }), 3)
    expect(blocks.map((b) => b.kind)).toEqual(['collapsed', 'lines', 'collapsed'])
    const visibleSame = blocks.filter((b) => b.kind === 'lines').flatMap((b) => b.lines).filter((l) => l.kind === 'same')
    expect(visibleSame).toHaveLength(6)
    const firstVisible = blocks[1].lines[0]
    expect(firstVisible).toEqual({ kind: 'same', text: 'line7', oldNo: 7, newNo: 7 })
    expect(blocks[0].lines).toHaveLength(6)
    expect(blocks[0].lines[0].text).toBe('line1')
    // Nothing is dropped.
    expect(allLines(blocks)).toHaveLength(20 + 1)
  })

  it('splits a long interior run into context, collapsed middle, context', () => {
    const oldText = numbered(30, {})
    const newText = numbered(30, { 1: 'X', 30: 'Y' })
    const blocks = diffMemory(oldText, newText, 3)
    expect(blocks.map((b) => b.kind)).toEqual(['lines', 'collapsed', 'lines'])
    // Interior run is lines 2..29 = 28 lines: 3 + 22 + 3.
    expect(blocks[1].lines).toHaveLength(22)
    expect(blocks[1].lines[0].text).toBe('line5')
    expect(blocks[2].lines.slice(0, 3).map((l) => l.text)).toEqual(['line27', 'line28', 'line29'])
  })

  it('keeps an interior run at or under 2*context as visible lines', () => {
    const blocks = diffMemory(numbered(8, {}), numbered(8, { 1: 'X', 8: 'Y' }), 3)
    expect(blocks.map((b) => b.kind)).toEqual(['lines'])
  })

  it('keeps a leading run at or under context visible', () => {
    const blocks = diffMemory(numbered(5), numbered(5, { 4: 'Z' }), 3)
    expect(blocks.map((b) => b.kind)).toEqual(['lines'])
  })

  it('treats an empty old text as all additions', () => {
    const blocks = diffMemory('', 'a\nb\n')
    expect(allLines(blocks)).toEqual([
      { kind: 'add', text: 'a', oldNo: null, newNo: 1 },
      { kind: 'add', text: 'b', oldNo: null, newNo: 2 },
    ])
  })

  it('treats an empty new text as all deletions', () => {
    expect(allLines(diffMemory('a\n', '')).map((l) => l.kind)).toEqual(['del'])
  })

  it('does not produce a phantom empty line for a missing trailing newline', () => {
    const lines = allLines(diffMemory('a\nb', 'a\nb\nc'))
    expect(lines.every((l) => l.text !== '')).toBe(true)
    expect(lines.filter((l) => l.kind === 'add').map((l) => l.text)).toContain('c')
  })

  it('keeps a genuinely blank line', () => {
    const lines = allLines(diffMemory('a\n\nb\n', 'a\n\nB\n'))
    expect(lines.filter((l) => l.kind === 'same').map((l) => l.text)).toEqual(['a', ''])
  })
})

describe('diffMemory with CRLF text', () => {
  it('shows lines without their carriage return, and diffs the lines as they are', () => {
    const lines = allLines(diffMemory('a\r\nb\r\nc\r\n', 'a\r\nB\r\nc\r\n'))
    expect(lines.map((l) => [l.kind, l.text])).toEqual([
      ['same', 'a'],
      ['del', 'b'],
      ['add', 'B'],
      ['same', 'c'],
    ])
  })

  it('still sees a line ending change as a change', () => {
    const lines = allLines(diffMemory('a\r\nb\r\n', 'a\nb\n'))
    expect(lines.filter((l) => l.kind !== 'same')).toHaveLength(4)
  })
})

describe('diffStats', () => {
  it('counts added and removed lines, ignoring collapsed unchanged ones', () => {
    const blocks = diffMemory(numbered(20), numbered(20, { 10: 'A' }) + 'tail\n', 3)
    expect(diffStats(blocks)).toEqual({ added: 2, removed: 1 })
  })

  it('is zero for no blocks', () => {
    expect(diffStats([])).toEqual({ added: 0, removed: 0 })
  })
})
