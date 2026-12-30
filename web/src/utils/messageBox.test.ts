import { describe, expect, it } from 'vitest'
import { holdsBack, putBack, takesFocusBack } from './messageBox'

describe('putBack', () => {
  it('puts an unsent message back into an empty box as it was', () => {
    expect(putBack(' check it\n', '')).toBe(' check it\n')
    expect(putBack('check it', ' \n')).toBe('check it')
  })

  it('keeps what was typed since, after it', () => {
    expect(putBack('check it', 'then open a PR')).toBe('check it\n\nthen open a PR')
  })

  it('leaves the typing alone when only picks were sent', () => {
    expect(putBack('', 'then open a PR')).toBe('then open a PR')
  })
})

describe('holdsBack', () => {
  it('is while a send is out and the box holds the next message', () => {
    expect(holdsBack(true, 'and this')).toBe(true)
  })

  it('is not for the send itself, nor once it is answered', () => {
    expect(holdsBack(true, '')).toBe(false)
    expect(holdsBack(true, ' \n')).toBe(false)
    expect(holdsBack(false, 'and this')).toBe(false)
  })
})

describe('takesFocusBack', () => {
  const free = { modes: true, fineHover: true, elsewhere: false, covered: false }

  it('is for a box with send modes whose focus went nowhere', () => {
    expect(takesFocusBack(free)).toBe(true)
  })

  it('is not for a box that locks for every reply', () => {
    expect(takesFocusBack({ ...free, modes: false })).toBe(false)
  })

  it('is not on a touch device, where it raises the keyboard', () => {
    expect(takesFocusBack({ ...free, fineHover: false })).toBe(false)
  })

  it('is not when the person went elsewhere, or a dialog covers the box', () => {
    expect(takesFocusBack({ ...free, elsewhere: true })).toBe(false)
    expect(takesFocusBack({ ...free, covered: true })).toBe(false)
  })
})
