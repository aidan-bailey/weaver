import { describe, expect, it, vi } from 'vitest'
import type { MessageFile } from './agentMessage'
import { stage } from './stagedFiles'
import { clearStaged, getStaged, subscribeStaged, takeStaged, updateStaged, uploadStaged } from './stagedFilesStore'

const file = (name: string) => new File(['abc'], name, { type: 'text/plain' })
const onItem = (f: File): MessageFile => ({ id: `id-${f.name}`, name: f.name, contentType: f.type, size: f.size })
const put = (sessionKey: string, ...names: string[]) =>
  updateStaged(sessionKey, (s) => ({ ...s, files: stage(s.files, names.map(file), undefined).held }))

/** An upload that each test ends itself. */
function held() {
  const waiting: { file: File; done: () => void; fail: () => void }[] = []
  const upload = vi.fn(
    (f: File) =>
      new Promise<MessageFile>((resolve, reject) => {
        waiting.push({ file: f, done: () => resolve(onItem(f)), fail: () => reject(new Error('no')) })
      }),
  )
  return { waiting, upload }
}

// The store is one per module, so each test takes its own session keys.
describe('the staged files of a send', () => {
  it('are taken once all are uploaded, with the namespace of the click, and leave the box empty', async () => {
    put('all', 'a', 'b')
    expect(await uploadStaged('all', 'team', async (f) => onItem(f))).toBe(true)
    expect(getStaged('all').out).not.toBeNull()
    expect(takeStaged('all', 'Look')).toEqual({ files: [onItem(file('a')), onItem(file('b'))], namespace: 'team' })
    expect(getStaged('all')).toMatchObject({ files: [], out: null, sent: { text: 'Look' } })
  })

  it('go with one send: a second while they upload does nothing', async () => {
    put('twice', 'a')
    const { waiting, upload } = held()
    const first = uploadStaged('twice', 'd', upload)
    expect(await uploadStaged('twice', 'd', upload)).toBe(false)
    expect(getStaged('twice').out).not.toBeNull()
    waiting[0].done()
    expect(await first).toBe(true)
    expect(upload).toHaveBeenCalledTimes(1)
  })

  it('stay, and the box opens again, when one fails', async () => {
    put('fails', 'a', 'b')
    const { waiting, upload } = held()
    const sending = uploadStaged('fails', 'd', upload)
    waiting[0].fail()
    expect(await sending).toBe(false)
    expect(getStaged('fails')).toMatchObject({ out: null, sent: null, files: [{ state: 'failed' }, { state: 'ready' }] })
  })

  it('are not sent, nor uploaded further, once someone signed out', async () => {
    put('out', 'a', 'b')
    const { waiting, upload } = held()
    const sending = uploadStaged('out', 'd', upload)
    clearStaged()
    // The next person stages a file of their own and sends it, all before the first upload ends.
    put('out', 'theirs')
    const theirs = uploadStaged('out', 'd', upload)
    waiting[0].done()
    expect(await sending).toBe(false)
    expect(getStaged('out').files).toMatchObject([{ name: 'theirs', state: 'uploading' }])
    waiting[1].done()
    expect(await theirs).toBe(true)
    expect(upload.mock.calls.map(([f]) => f.name)).toEqual(['a', 'theirs'])
    expect(takeStaged('out', '').files.map((f) => f.id)).toEqual(['id-theirs'])
  })

  it('are not touched by a message that went without them', () => {
    put('plain', 'a')
    const before = getStaged('plain')
    expect(takeStaged('plain', 'Look')).toEqual({ files: [], namespace: undefined })
    expect(getStaged('plain')).toBe(before)
  })

  it('are refused only until the next message goes', () => {
    updateStaged('refused', (s) => ({ ...s, refused: [{ reason: 'empty', name: 'a' }] }))
    takeStaged('refused', 'Look')
    expect(getStaged('refused')).toMatchObject({ refused: [], sent: null })
  })

  it('tell each message apart, also two with the same words', async () => {
    const seqs: (number | undefined)[] = []
    for (let i = 0; i < 2; i++) {
      put('same', 'a')
      await uploadStaged('same', 'd', async (f) => onItem(f))
      takeStaged('same', 'Look')
      seqs.push(getStaged('same').sent?.seq)
    }
    expect(seqs[0]).not.toBe(seqs[1])
  })
})

describe('the store', () => {
  it('keeps sessions apart, and tells a subscriber only of a change', () => {
    const one = vi.fn()
    const other = vi.fn()
    subscribeStaged('one', one)
    const leave = subscribeStaged('other', other)
    put('one', 'a')
    updateStaged('one', (s) => s)
    expect(one).toHaveBeenCalledTimes(1)
    expect(other).not.toHaveBeenCalled()
    expect(getStaged('other').files).toEqual([])
    leave()
    put('other', 'a')
    expect(other).not.toHaveBeenCalled()
  })

  it("forgets every session's files at once and tells their subscribers", () => {
    put('first', 'a')
    const listener = vi.fn()
    subscribeStaged('first', listener)
    clearStaged()
    expect(getStaged('first').files).toEqual([])
    expect(listener).toHaveBeenCalledTimes(1)
  })
})
