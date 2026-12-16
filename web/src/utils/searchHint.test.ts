import { describe, expect, it } from 'vitest'
import { withShortcutHint } from './searchHint'

describe('withShortcutHint', () => {
  it('appends the slash hint when the device has a keyboard and a mouse', () => {
    expect(withShortcutHint('Search items...', true)).toBe('Search items... (/)')
  })

  it('leaves the placeholder alone on a touch screen', () => {
    expect(withShortcutHint('Search items...', false)).toBe('Search items...')
  })
})
