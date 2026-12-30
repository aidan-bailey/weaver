import { describe, expect, it, vi } from 'vitest'
import { blobWithin } from './blobWithin'

/** An answer whose body comes in chunks of 4 bytes, `chunks` of them; `read` counts those taken. */
function answer(chunks: number, headers: Record<string, string> = {}) {
  let read = 0
  const cancel = vi.fn()
  const body = new ReadableStream<Uint8Array>(
    {
      pull(controller) {
        if (read === chunks) return controller.close()
        read++
        controller.enqueue(new Uint8Array(4))
      },
      cancel,
    },
    { highWaterMark: 0 },
  )
  return { res: new Response(body, { headers }), cancel, taken: () => read }
}

describe('blobWithin', () => {
  it('reads a body of at most the limit, with the type of the answer', async () => {
    const blob = await blobWithin(answer(3, { 'Content-Type': 'image/png', 'Content-Length': '12' }).res, 12)
    expect(blob?.size).toBe(12)
    expect(blob?.type).toBe('image/png')
  })

  it('reads nothing of a body the answer says is longer', async () => {
    const { res, cancel, taken } = answer(100, { 'Content-Length': '400' })
    expect(await blobWithin(res, 12)).toBeNull()
    expect(cancel).toHaveBeenCalled()
    expect(taken()).toBe(0)
  })

  it('stops at the limit where the answer gives no length', async () => {
    const { res, cancel, taken } = answer(100)
    expect(await blobWithin(res, 12)).toBeNull()
    expect(cancel).toHaveBeenCalled()
    expect(taken()).toBe(4)
  })
})
