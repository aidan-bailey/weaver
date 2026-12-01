import { describe, it, expect } from 'vitest'
import { rehypeSourcePos } from './inlineAnchor'

describe('rehypeSourcePos', () => {
  it('stamps dataSrcLine on task-list-item li elements while preserving text-span wrapping', () => {
    const tree = {
      type: 'root',
      children: [
        {
          type: 'element',
          tagName: 'ul',
          properties: { className: ['contains-task-list'] },
          children: [
            {
              type: 'element',
              tagName: 'li',
              properties: { className: ['task-list-item'] },
              position: {
                start: { line: 3, column: 1 },
                end: { line: 3, column: 20 },
              },
              children: [
                {
                  type: 'element',
                  tagName: 'input',
                  properties: { type: 'checkbox', disabled: true },
                  children: [],
                },
                {
                  type: 'text',
                  value: ' Do something',
                  position: {
                    start: { line: 3, column: 7 },
                    end: { line: 3, column: 20 },
                  },
                },
              ],
            },
            {
              type: 'element',
              tagName: 'li',
              properties: { className: 'task-list-item extra-class' },
              position: {
                start: { line: 4, column: 1 },
                end: { line: 4, column: 18 },
              },
              children: [
                {
                  type: 'text',
                  value: ' Another task',
                  position: {
                    start: { line: 4, column: 7 },
                    end: { line: 4, column: 18 },
                  },
                },
              ],
            },
            {
              type: 'element',
              tagName: 'li',
              properties: { className: ['plain-item'] },
              position: {
                start: { line: 5, column: 1 },
                end: { line: 5, column: 15 },
              },
              children: [
                {
                  type: 'text',
                  value: 'Plain bullet',
                  position: {
                    start: { line: 5, column: 3 },
                    end: { line: 5, column: 15 },
                  },
                },
              ],
            },
          ],
        },
      ],
    }

    rehypeSourcePos()(tree)

    const ul = tree.children[0]
    const taskLiArrayClass = ul.children[0]
    const taskLiStringClass = ul.children[1]
    const plainLi = ul.children[2]

    expect((taskLiArrayClass.properties as Record<string, unknown>).dataSrcLine).toBe(3)
    expect((taskLiStringClass.properties as Record<string, unknown>).dataSrcLine).toBe(4)
    expect((plainLi.properties as Record<string, unknown>).dataSrcLine).toBeUndefined()

    // Existing text-span wrapping is preserved
    const wrappedSpan = taskLiArrayClass.children[1] as {
      type: string
      tagName?: string
      properties?: Record<string, unknown>
    }
    expect(wrappedSpan.type).toBe('element')
    expect(wrappedSpan.tagName).toBe('span')
    expect(wrappedSpan.properties).toEqual({
      dataSrcLine: 3,
      dataSrcCol: 7,
      dataSrcEndLine: 3,
      dataSrcEndCol: 20,
    })
  })

  it('does not wrap text inside code or pre elements', () => {
    const tree = {
      type: 'root',
      children: [
        {
          type: 'element',
          tagName: 'pre',
          properties: {},
          children: [
            {
              type: 'element',
              tagName: 'code',
              properties: {},
              children: [
                {
                  type: 'text',
                  value: 'const x = 1',
                  position: {
                    start: { line: 2, column: 1 },
                    end: { line: 2, column: 12 },
                  },
                },
              ],
            },
          ],
        },
      ],
    }

    rehypeSourcePos()(tree)

    const code = tree.children[0].children[0]
    expect(code.children[0].type).toBe('text')
  })
})
