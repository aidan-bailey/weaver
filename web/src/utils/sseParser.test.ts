import { describe, expect, it } from 'vitest'
import { createSSEParser } from './sseParser'

type Frame = { id?: string; event: string; data: string }

function collect() {
  const frames: Frame[] = []
  const feed = createSSEParser((f) => frames.push(f))
  return { frames, feed }
}

describe('createSSEParser', () => {
  it('joins a frame split mid-line across three chunks', () => {
    const { frames, feed } = collect()
    feed('id: 5\nevent: text_')
    feed('delta\ndata: {"seq":5,')
    feed('"text":"Hel"}\n\n')
    expect(frames).toEqual([{ id: '5', event: 'text_delta', data: '{"seq":5,"text":"Hel"}' }])
  })

  it('ignores comments such as pings', () => {
    const { frames, feed } = collect()
    feed(': ping\n\n')
    expect(frames).toEqual([])
  })

  it('yields two frames from one chunk', () => {
    const { frames, feed } = collect()
    feed('id: 1\nevent: a\ndata: x\n\nid: 2\nevent: b\ndata: y\n\n')
    expect(frames.map((f) => [f.id, f.event, f.data])).toEqual([['1', 'a', 'x'], ['2', 'b', 'y']])
  })

  it('joins multi-line data with newlines and defaults the event to message', () => {
    const { frames, feed } = collect()
    feed('data: one\ndata: two\n\n')
    expect(frames).toEqual([{ event: 'message', data: 'one\ntwo' }])
  })

  it('handles CRLF line endings', () => {
    const { frames, feed } = collect()
    feed('id: 9\r\nevent: turn_done\r\ndata: {}\r\n\r\n')
    expect(frames).toEqual([{ id: '9', event: 'turn_done', data: '{}' }])
  })
})
