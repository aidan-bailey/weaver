import { describe, expect, it, vi } from 'vitest'
import type { MessageFile } from './agentMessage'
import { filesIn, filesOfSend, MAX_FILES, namePasted, pastesFiles, stage, uploadAll, type StagedFile } from './stagedFiles'

const file = (name: string, size = 3, type = 'text/plain') => new File([new Uint8Array(size)], name, { type })
const names = (held: StagedFile[]) => held.map((f) => f.name)
const onItem = (f: File): MessageFile => ({ id: `id-${f.name}`, name: f.name, contentType: f.type, size: f.size })

describe('stage', () => {
  it('stages each file with its name, size and type, ready to upload', () => {
    const { held, refused } = stage([], [file('a.txt')], 10)
    expect(refused).toEqual([])
    expect(held).toMatchObject([{ name: 'a.txt', size: 3, contentType: 'text/plain', state: 'ready', sent: 0, attachmentId: '' }])
  })

  it('refuses by name a file over the limit and an empty one, and stages the rest', () => {
    const { held, refused } = stage([], [file('big', 11), file('fits', 10), file('none', 0), file('b')], 10)
    expect(names(held)).toEqual(['fits', 'b'])
    expect(refused).toEqual([
      { reason: 'too_large', name: 'big' },
      { reason: 'empty', name: 'none' },
    ])
  })

  it('refuses none by size while the limit is not known', () => {
    expect(stage([], [file('big', 5000)], undefined).refused).toEqual([])
  })

  it('refuses the eleventh by name, counting those already held', () => {
    const { held } = stage([], Array.from({ length: MAX_FILES - 1 }, (_, i) => file(`${i}`)), 10)
    const after = stage(held, [file('tenth'), file('eleventh')], 10)
    expect(names(after.held)).toHaveLength(10)
    expect(names(after.held)).toContain('tenth')
    expect(after.refused).toEqual([{ reason: 'too_many', name: 'eleventh' }])
  })

  it('leaves room behind a file it refuses', () => {
    const { held } = stage([], Array.from({ length: MAX_FILES - 1 }, (_, i) => file(`${i}`)), 10)
    expect(names(stage(held, [file('none', 0), file('tenth')], 10).held)).toContain('tenth')
  })

  it('makes two chips of a file added twice, each its own', () => {
    const same = file('a.txt')
    const { held } = stage(stage([], [same], 10).held, [same], 10)
    expect(names(held)).toEqual(['a.txt', 'a.txt'])
    expect(held[0].key).not.toBe(held[1].key)
  })
})

/** Files in a box, with the uploads they got. */
function box(...added: File[]) {
  let held = stage([], added, undefined).held
  const update = (key: string, change: Partial<StagedFile>) => {
    held = held.map((f) => (f.key === key ? { ...f, ...change } : f))
  }
  return {
    held: () => held,
    update,
    remove: (name: string) => {
      held = held.filter((f) => f.name !== name)
    },
    states: () => held.map((f) => f.state),
  }
}

describe('uploadAll', () => {
  it('uploads one at a time, in order, and gives every file as the item has it', async () => {
    const b = box(file('a'), file('b'))
    let out = 0
    const upload = vi.fn(async (f: File, onProgress: (bytes: number) => void) => {
      expect(++out).toBe(1)
      expect(b.held().find((s) => s.file === f)?.state).toBe('uploading')
      onProgress(2)
      expect(b.held().find((s) => s.file === f)?.sent).toBe(2)
      await Promise.resolve()
      out--
      return { ...onItem(f), name: `${f.name} as stored` }
    })
    expect(await uploadAll(b.held, b.update, upload)).toEqual([
      { id: 'id-a', name: 'a as stored', contentType: 'text/plain', size: 3 },
      { id: 'id-b', name: 'b as stored', contentType: 'text/plain', size: 3 },
    ])
    expect(b.states()).toEqual(['uploaded', 'uploaded'])
  })

  it('stops at the first failure and keeps what is uploaded; the next call uploads only the rest', async () => {
    const b = box(file('a'), file('b'), file('c'))
    const why = new Error('no')
    const failing = vi.fn(async (f: File) => {
      if (f.name === 'b') throw why
      return onItem(f)
    })
    expect(await uploadAll(b.held, b.update, failing)).toBeNull()
    expect(b.states()).toEqual(['uploaded', 'failed', 'ready'])
    expect(b.held()[1].error).toBe(why)

    const upload = vi.fn(async (f: File) => onItem(f))
    expect((await uploadAll(b.held, b.update, upload))?.map((f) => f.id)).toEqual(['id-a', 'id-b', 'id-c'])
    expect(upload.mock.calls.map(([f]) => f.name)).toEqual(['b', 'c'])
    expect(b.held()[1].error).toBeUndefined()
  })

  it('does not upload a file removed while an earlier one uploads', async () => {
    const b = box(file('a'), file('b'), file('c'))
    const upload = vi.fn(async (f: File) => {
      if (f.name === 'a') b.remove('b')
      return onItem(f)
    })
    expect((await uploadAll(b.held, b.update, upload))?.map((f) => f.id)).toEqual(['id-a', 'id-c'])
    expect(upload).toHaveBeenCalledTimes(2)
  })
})

describe('filesOfSend', () => {
  it('gives chips that are on the item already, so nothing uploads again', async () => {
    const sent = [onItem(file('a')), onItem(file('b'))]
    const held = filesOfSend(sent)
    expect(held).toMatchObject([
      { name: 'a', file: null, state: 'uploaded', attachmentId: 'id-a' },
      { name: 'b', file: null, state: 'uploaded', attachmentId: 'id-b' },
    ])
    const upload = vi.fn()
    expect(await uploadAll(() => held, vi.fn(), upload)).toEqual(sent)
    expect(upload).not.toHaveBeenCalled()
  })
})

describe('namePasted', () => {
  it('numbers the images a browser calls image.png, and keeps every other name', () => {
    const png = () => file('image.png', 3, 'image/png')
    const first = namePasted([png(), file('notes.txt'), png()], 0)
    expect(first.files.map((f) => f.name)).toEqual(['pasted-1.png', 'notes.txt', 'pasted-2.png'])
    expect(first.files[0]).toMatchObject({ type: 'image/png', size: 3 })
    expect(namePasted([png()], first.pasted).files[0].name).toBe('pasted-3.png')
  })
})

describe('pastesFiles', () => {
  const picture = file('image.png', 3, 'image/png')
  const found = (files: File[], folders: string[] = []) => ({ files, folders })

  it('is the text alone where there are no files', () => {
    expect(pastesFiles('words', found([]))).toBe(false)
    expect(pastesFiles('', found([]))).toBe(false)
  })

  it('is the text alone where the only files are pictures of it, as of copied cells', () => {
    expect(pastesFiles('1\t2', found([picture]))).toBe(false)
    expect(pastesFiles('1\t2', found([picture, picture]))).toBe(false)
  })

  it('is the files where there is no text: a screenshot', () => {
    expect(pastesFiles('', found([picture]))).toBe(true)
    expect(pastesFiles('', found([file('a.txt')]))).toBe(true)
  })

  it('is the files where one has a name of its own: the text is that name', () => {
    expect(pastesFiles('a.txt', found([file('a.txt')]))).toBe(true)
    expect(pastesFiles('a.txt', found([picture, file('a.txt')]))).toBe(true)
  })

  it('is the files where a folder is among them, so that it is refused by name', () => {
    expect(pastesFiles('src', found([], ['src']))).toBe(true)
    expect(pastesFiles('src', found([picture], ['src']))).toBe(true)
  })
})

describe('filesIn', () => {
  const item = (f: File, isDirectory = false) => ({
    kind: 'file',
    getAsFile: () => f,
    webkitGetAsEntry: () => ({ isDirectory, name: f.name }),
  })
  const transfer = (items: object[], files: File[] = []) => ({ items, files }) as unknown as DataTransfer

  it('takes every file and names the folders apart; text is neither', () => {
    const found = filesIn(transfer([item(file('a')), { kind: 'string' }, item(file('src'), true), item(file('b'))]))
    expect(found.files.map((f) => f.name)).toEqual(['a', 'b'])
    expect(found.folders).toEqual(['src'])
  })

  it('takes the plain list where the items say nothing', () => {
    expect(filesIn(transfer([], [file('a')])).files.map((f) => f.name)).toEqual(['a'])
    expect(filesIn(transfer([{ kind: 'string' }]))).toEqual({ files: [], folders: [] })
  })
})
