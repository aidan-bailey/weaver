import { describe, expect, it } from 'vitest'
import { createScrollLock } from './scrollLock'

describe('createScrollLock', () => {
  it('hides the overflow while held and restores what was there', () => {
    const style = { overflow: 'clip' }
    const lock = createScrollLock(() => style)
    const release = lock()
    expect(style.overflow).toBe('hidden')
    release()
    expect(style.overflow).toBe('clip')
  })

  it('stays locked until the last of several holds is released, in any order', () => {
    const style = { overflow: '' }
    const lock = createScrollLock(() => style)
    const first = lock()
    const second = lock()
    first()
    expect(style.overflow).toBe('hidden')
    second()
    expect(style.overflow).toBe('')
  })

  it('ignores a second release of the same hold', () => {
    const style = { overflow: '' }
    const lock = createScrollLock(() => style)
    const first = lock()
    const second = lock()
    first()
    first()
    expect(style.overflow).toBe('hidden')
    second()
    expect(style.overflow).toBe('')
  })

  it('locks again after a full release', () => {
    const style = { overflow: '' }
    const lock = createScrollLock(() => style)
    lock()()
    const again = lock()
    expect(style.overflow).toBe('hidden')
    again()
    expect(style.overflow).toBe('')
  })
})
