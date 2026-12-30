import { describe, expect, it } from 'vitest'
import { putBack } from './messageDraft'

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
