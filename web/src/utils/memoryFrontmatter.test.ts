import { describe, it, expect } from 'vitest'
import { NEW_MEMORY_TEMPLATE, splitMemory } from './memoryFrontmatter'

describe('splitMemory', () => {
  it('reports none when there is no frontmatter', () => {
    expect(splitMemory('# Title')).toEqual({ frontmatter: { status: 'none' }, body: '# Title' })
  })

  it('reports malformed when the block never closes', () => {
    const content = '---\nname: x\n'
    expect(splitMemory(content)).toEqual({ frontmatter: { status: 'malformed' }, body: content })
  })

  it('reads name and description, stripping quotes, and drops one blank line from the body', () => {
    const r = splitMemory('---\nname: "A"\ndescription: \'B\'\n---\n\nbody')
    expect(r.frontmatter).toEqual({
      status: 'ok',
      fields: [
        { key: 'name', value: '"A"' },
        { key: 'description', value: "'B'" },
      ],
      name: 'A',
      description: 'B',
    })
    expect(r.body).toBe('body')
  })

  it('treats CRLF and a BOM the same as LF', () => {
    const lf = splitMemory('---\nname: "A"\ndescription: \'B\'\n---\n\nbody')
    const crlf = splitMemory('\uFEFF---\r\nname: "A"\r\ndescription: \'B\'\r\n---\r\n\r\nbody')
    expect(crlf).toEqual(lf)
  })

  it('counts a block scalar description as absent', () => {
    const r = splitMemory('---\nname: X\ndescription: >\n  folded\n---\n')
    expect(r.frontmatter).toMatchObject({ status: 'ok', name: 'X', description: '' })
  })

  it('keeps a nested mapping raw and preserves field order', () => {
    const r = splitMemory('---\nname: N\nmetadata:\n  type: user\ndescription: D\n---\nbody')
    expect(r.frontmatter).toMatchObject({
      status: 'ok',
      fields: [
        { key: 'name', value: 'N' },
        { key: 'metadata', value: '\n  type: user' },
        { key: 'description', value: 'D' },
      ],
      name: 'N',
      description: 'D',
    })
  })

  it('appends several continuation lines to the previous field', () => {
    const r = splitMemory('---\nmetadata:\n  a: 1\n  b: 2\n---\n')
    expect(r.frontmatter).toMatchObject({
      fields: [{ key: 'metadata', value: '\n  a: 1\n  b: 2' }],
    })
  })

  it('does not cut the body at a later --- line', () => {
    const r = splitMemory('---\nname: X\n---\ntext\n---\nmore')
    expect(r.body).toBe('text\n---\nmore')
  })

  it('uses the last of a repeated key, as the server does', () => {
    const r = splitMemory('---\nname: first\nname: second\n---\n')
    expect(r.frontmatter).toMatchObject({ name: 'second' })
  })

  it('leaves name empty when the key is absent', () => {
    const r = splitMemory('---\ndescription: only\n---\n')
    expect(r.frontmatter).toMatchObject({ name: '', description: 'only' })
  })

  it('reads an empty block', () => {
    const r = splitMemory('---\n---\nbody')
    expect(r.frontmatter).toEqual({ status: 'ok', fields: [], name: '', description: '' })
    expect(r.body).toBe('body')
  })

  it('reads the new-file template as frontmatter with empty fields', () => {
    expect(splitMemory(NEW_MEMORY_TEMPLATE).frontmatter).toEqual({
      status: 'ok',
      fields: [
        { key: 'name', value: '' },
        { key: 'description', value: '' },
      ],
      name: '',
      description: '',
    })
  })
})
