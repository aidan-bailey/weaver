import { describe, it, expect } from 'vitest'
import { diffMemory } from './memoryDiff'
import { utf8ByteLength } from './memoryPath'
import { toEditorText, toStoredText, usesCrlf } from './memoryEol'

describe('usesCrlf', () => {
  it('is true when every line break is CRLF', () => {
    expect(usesCrlf('a\r\nb\r\n')).toBe(true)
    expect(usesCrlf('a\r\nb')).toBe(true)
  })

  it('is false for LF text, text with no line break and the empty text', () => {
    expect(usesCrlf('a\nb\n')).toBe(false)
    expect(usesCrlf('one line')).toBe(false)
    expect(usesCrlf('')).toBe(false)
  })

  it('is false for mixed endings', () => {
    expect(usesCrlf('a\r\nb\nc\r\n')).toBe(false)
  })
})

describe('toEditorText and toStoredText', () => {
  it('round-trips a CRLF text', () => {
    const stored = 'one\r\ntwo\r\nthree\r\n'
    const editor = toEditorText(stored, true)
    expect(editor).toBe('one\ntwo\nthree\n')
    expect(toStoredText(editor, true)).toBe(stored)
  })

  it('changes only the edited line of a CRLF file', () => {
    const stored = 'one\r\ntwo\r\nthree\r\n'
    const edited = toEditorText(stored, true).replace('two', 'TWO')
    const blocks = diffMemory(stored, toStoredText(edited, true))
    const changed = blocks.flatMap((b) => b.lines).filter((l) => l.kind !== 'same')
    expect(changed.map((l) => [l.kind, l.text])).toEqual([
      ['del', 'two'],
      ['add', 'TWO'],
    ])
  })

  it('leaves an LF text untouched in both directions', () => {
    expect(toEditorText('a\nb\n', false)).toBe('a\nb\n')
    expect(toStoredText('a\nb\n', false)).toBe('a\nb\n')
  })

  it('leaves a mixed text as it is when the baseline is not CRLF', () => {
    const mixed = 'a\r\nb\nc\r\n'
    expect(toEditorText(mixed, usesCrlf(mixed))).toBe(mixed)
    expect(toStoredText(mixed, usesCrlf(mixed))).toBe(mixed)
  })

  it('does not double the carriage return of text that is already CRLF', () => {
    expect(toStoredText('a\r\nb', true)).toBe('a\r\nb')
  })

  it('counts the carriage returns in the stored size', () => {
    expect(utf8ByteLength(toStoredText('a\nb\n', true))).toBe(6)
  })
})
