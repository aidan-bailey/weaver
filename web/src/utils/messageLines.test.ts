import { describe, expect, it } from 'vitest'
import { foldLines, foldMessage } from './messageLines'

const lines = (n: number) => Array.from({ length: n }, (_, i) => `line ${i + 1}`).join('\n')

describe('foldLines', () => {
  it('shows a text of as many lines as fit whole', () => {
    expect(foldLines(lines(12), 12)).toEqual({ shown: lines(12), more: 0 })
  })

  it('folds what is over', () => {
    expect(foldLines(lines(13), 12)).toEqual({ shown: lines(12), more: 1 })
    expect(foldLines(lines(40), 12)).toEqual({ shown: lines(12), more: 28 })
  })

  it('counts no line behind a trailing newline', () => {
    expect(foldLines(`${lines(12)}\n`, 12)).toEqual({ shown: `${lines(12)}\n`, more: 0 })
    expect(foldLines(`${lines(13)}\n`, 12)).toEqual({ shown: lines(12), more: 1 })
  })

  it('counts an empty line inside the text', () => {
    expect(foldLines('a\n\nb', 2)).toEqual({ shown: 'a\n', more: 1 })
  })

  it('has nothing to fold in an empty text', () => {
    expect(foldLines('', 0)).toEqual({ shown: '', more: 0 })
  })
})

describe('foldMessage', () => {
  it('counts the lines over the whole message', () => {
    expect(foldMessage([lines(8), lines(8), 'last'], 12)).toEqual([
      { shown: lines(8), more: 0 },
      { shown: lines(4), more: 4 },
      { shown: '', more: 1 },
    ])
  })

  it('shows all of a message that fits, a part without words included', () => {
    expect(foldMessage([lines(6), '', lines(6)], 12)).toEqual([
      { shown: lines(6), more: 0 },
      { shown: '', more: 0 },
      { shown: lines(6), more: 0 },
    ])
  })

  it('folds nothing once opened', () => {
    expect(foldMessage([lines(20), lines(20)], Infinity).map((f) => f.more)).toEqual([0, 0])
  })
})
