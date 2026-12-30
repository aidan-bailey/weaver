import { describe, expect, it } from 'vitest'
import { plainPreview } from './plainPreview'

describe('plainPreview', () => {
  it('puts headings, paragraphs and lists on one line without their markers', () => {
    expect(plainPreview('## Context\r\n\r\nThe page is **slow**.\n\n- first point\n* second point\n1. a step\n- [x] done\n- [ ] to do\n\n> quoted'))
      .toBe('Context The page is slow. first point second point 1. a step done to do quoted')
  })

  it('drops emphasis and strikethrough, nested too', () => {
    expect(plainPreview('**bold *and* italic** _this_ __that__ ***both*** ~~gone~~')).toBe('bold and italic this that both gone')
  })

  it('keeps underscores and asterisks that are not emphasis', () => {
    expect(plainPreview('snake_case_name, 2 * 3 * 4 and a[i][j]')).toBe('snake_case_name, 2 * 3 * 4 and a[i][j]')
  })

  it('keeps code as it is written, without its backticks', () => {
    expect(plainPreview('Call `foo(**kwargs)` or [`bar_baz_`](https://example.com)\n\n```ts\nconst a = `*b*`\n```\nafter'))
      .toBe('Call foo(**kwargs) or bar_baz_ const a = `*b*` after')
    expect(plainPreview('```\nnever closed')).toBe('never closed')
  })

  it('shows an escaped character, not its backslash', () => {
    expect(plainPreview('\\*not italic\\* and 1\\. no list')).toBe('*not italic* and 1. no list')
  })

  it('shows the text of links and images, not their addresses', () => {
    expect(plainPreview('See [the docs](https://example.com/a_(b)_c) and ![a screenshot](/api/v1/x.png), [![badge](b.svg)](https://ci)'))
      .toBe('See the docs and a screenshot, badge')
    expect(plainPreview('<https://example.com/a_b_c>')).toBe('https://example.com/a_b_c')
  })

  it('drops rules, heading underlines and table lines', () => {
    expect(plainPreview('Title\n=====\n\n---\n\n| A | B |\n|---|:-:|\n| 1 | 2 |')).toBe('Title A B 1 2')
  })

  it('is empty for a blank text or one of markup only', () => {
    expect(plainPreview('')).toBe('')
    expect(plainPreview(' \n\n ')).toBe('')
    expect(plainPreview('---\n##\n')).toBe('')
  })

  it('cuts a long text', () => {
    const preview = plainPreview('word '.repeat(5000))
    expect(preview.length).toBeLessThanOrEqual(301)
    expect(preview.endsWith('…')).toBe(true)
  })
})
